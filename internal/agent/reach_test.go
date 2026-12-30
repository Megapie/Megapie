package agent

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
)

// fakeReach answers reachProbe from answers (a base missing is down), and
// starts with no probe made.
func fakeReach(t *testing.T, answers map[string]bool) *sync.Mutex {
	t.Helper()
	var mu sync.Mutex
	was, age := reachProbe, reachAge
	reachProbe = func(base string) bool { mu.Lock(); defer mu.Unlock(); return answers[base] }
	reachAge = time.Hour
	// a probe an earlier test's Drift left out is waited for, not cut
	// off: its answer is written into reach.m, so a nil map there panics
	reachForget()
	t.Cleanup(func() {
		reachForget()
		reachProbe, reachAge = was, age
	})
	return &mu
}

// reachSettle is how long a test waits for the reach probes out to
// answer. Past a fixed 5s on a loaded machine (#10061). It is a bar for a hung
// probe, not an expected time.
const reachSettle = time.Minute

// reachForget drops every answer, so the next Drift asks again. A probe
// still out (one the last Drift started, for an address it was just set
// at) is waited for first: its answer would be written into no map.
func reachForget() {
	for deadline := time.Now().Add(reachSettle); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		reach.Lock()
		busy := false
		for _, r := range reach.m {
			busy = busy || r.busy
		}
		if !busy {
			reach.m = nil
			reach.Unlock()
			return
		}
		reach.Unlock()
	}
	panic("a reach probe never answered")
}

// TestFakeReachWaitsForAProbeOut: a probe an earlier test started and
// left out (any Drift starts one) still answers into reach.m after
// fakeReach has started the next test. Dropping the map under it panicked
// the whole package on ubuntu CI (a233f85b2, reach.go:268).
func TestFakeReachWaitsForAProbeOut(t *testing.T) {
	reachForget()
	answered := make(chan struct{})
	probed("left out", func() bool {
		time.Sleep(50 * time.Millisecond)
		close(answered)
		return true
	})
	fakeReach(t, nil)
	select {
	case <-answered:
	default:
		t.Fatal("fakeReach began before the probe left out answered")
	}
}

// driftSettled is the agent's drift once the probes it starts have
// answered: the first ask only starts them.
func driftSettled(t *testing.T, a *Agent) *Drift {
	t.Helper()
	a.Drift()
	for deadline := time.Now().Add(reachSettle); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		reach.Lock()
		busy := false
		for _, r := range reach.m {
			busy = busy || r.busy
		}
		reach.Unlock()
		if !busy {
			return a.Drift()
		}
	}
	t.Fatal("the probes never answered")
	return nil
}

// codexAt is this machine's Codex connected on fake/m1, its config then
// pointed at magpie by base as the user wrote it (#816).
func codexAt(t *testing.T, base string) (string, func() string) {
	t.Helper()
	home, read := codexHome(t, `{"OPENAI_API_KEY":"sk-x"}`, "")
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	cx := codex(home)
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	if err := edit.SetTOMLTop(cx.Path, edit.KV{Path: "openai_base_url", Value: base + gateway.CodexPath}); err != nil {
		t.Fatal(err)
	}
	if err := edit.SetTOMLKey(cx.Path, "model_providers."+codexID, "base_url", base+"/v1"); err != nil {
		t.Fatal(err)
	}
	if c := codex(home).Check(); c != "" {
		t.Fatal(c)
	}
	return home, read
}

// #1013 (cjyrainbow): Codex on Windows, its WSL agent reading Windows'
// config, pointed at magpie by Windows' address as WSL sees it and a
// portproxy of the user's to 127.0.0.1. After a reboot the portproxy
// listened no more, and the Agents page still said connected: the config
// was right. Now the address is tried, and one where nothing answers
// while magpie does on loopback is told, with what has to listen there.
func TestKeptAddressNotAnswering(t *testing.T) {
	kept := "http://172.28.96.1:" + gateway.Port()
	answers := map[string]bool{gateway.URL(): true}
	mu := fakeReach(t, answers)
	home, _ := codexAt(t, kept)

	d := driftSettled(t, codex(home))
	if d == nil || d.Kind != "unreachable" || d.Addr != kept {
		t.Fatalf("drift %+v", d)
	}
	if !strings.Contains(d.Detail, kept) || !strings.Contains(d.Detail, gateway.URL()) {
		t.Fatalf("detail: %s", d.Detail)
	}

	// the forward is back: connected again
	mu.Lock()
	answers[kept] = true
	mu.Unlock()
	reachForget()
	if d := driftSettled(t, codex(home)); d != nil {
		t.Fatalf("answering, still %+v", d)
	}

	// magpie's gateway itself down: nothing answers anywhere, which is no
	// fault of the address
	mu.Lock()
	answers[kept], answers[gateway.URL()] = false, false
	mu.Unlock()
	reachForget()
	if d := driftSettled(t, codex(home)); d != nil {
		t.Fatalf("gateway down, told %+v", d)
	}
}

// The first ask doesn't wait for the network: Drift answers at once, and
// the probe's answer shows at a later ask.
func TestKeptAddressProbeNeverWaitedFor(t *testing.T) {
	kept := "http://172.28.96.1:" + gateway.Port()
	fakeReach(t, map[string]bool{gateway.URL(): true})
	home, _ := codexAt(t, kept)
	release := make(chan struct{})
	slow := reachProbe
	reachProbe = func(base string) bool { <-release; return slow(base) }
	// the probe can't answer before release is closed, below: a Drift that
	// waited for it would never return, so how long Drift takes on a busy
	// machine (its files) is no measure of it
	done := make(chan *Drift, 1)
	go func() { done <- codex(home).Drift() }()
	select {
	case d := <-done:
		if d != nil {
			t.Fatalf("drift before any answer: %+v", d)
		}
	case <-time.After(30 * time.Second):
		close(release)
		<-done
		t.Fatal("Drift waited for the probe")
	}
	close(release)
	if d := driftSettled(t, codex(home)); d == nil || d.Kind != "unreachable" {
		t.Fatalf("drift %+v", d)
	}
}

// Codex on loopback is never probed: there is nothing apart from the
// gateway to try.
func TestLoopbackNotProbed(t *testing.T) {
	var asked []string
	var mu sync.Mutex
	fakeReach(t, nil)
	reachProbe = func(base string) bool { mu.Lock(); asked = append(asked, base); mu.Unlock(); return false }
	home, _ := codexHome(t, `{"OPENAI_API_KEY":"sk-x"}`, "")
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	cx := codex(home)
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	if d := driftSettled(t, cx); d != nil {
		t.Fatalf("drift %+v", d)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 0 {
		t.Fatalf("probed %v", asked)
	}
}

// The probe takes any HTTP answer for one (a gateway shared on the network
// answers 401 without a key) and a refused connection for none.
func TestReachProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("asked %s", r.URL.Path)
		}
		http.Error(w, "no key", http.StatusUnauthorized)
	}))
	if !realReachProbe(srv.URL) {
		t.Fatal("a 401 taken for nothing listening")
	}
	srv.Close()
	if realReachProbe(srv.URL) {
		t.Fatal("a closed port taken for an answer")
	}
}
