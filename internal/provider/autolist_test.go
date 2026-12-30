package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agentenv"
	"github.com/yetone/magpie/internal/catalog"
)

func autolistHome(t *testing.T) {
	t.Helper()
	isolate(t)
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("PATH", h)
	for _, v := range agentenv.Vars {
		t.Setenv(v, "")
	}
}

// relayList serves an OpenAI-compatible /v1/models of the ids it holds,
// and counts the times it was asked.
type relayList struct {
	ids   atomic.Value
	asked atomic.Int32
	srv   *httptest.Server
}

func newRelayList(t *testing.T, ids ...string) *relayList {
	r := &relayList{}
	r.ids.Store(ids)
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v1/models" {
			http.NotFound(w, req)
			return
		}
		r.asked.Add(1)
		var data []map[string]any
		for _, id := range r.ids.Load().([]string) {
			data = append(data, map[string]any{"id": id, "object": "model", "owned_by": "relay"})
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *relayList) set(ids ...string) { r.ids.Store(ids) }

func servedIDs(t *testing.T, id string) []string {
	t.Helper()
	p, err := Find(id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range p.Exposed() {
		out = append(out, m.ID)
	}
	return out
}

func refetchRelay(t *testing.T, id string) {
	t.Helper()
	p, err := Find(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Refetch(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// The gateway fetches a fetched list again once it is KeptListEvery old,
// and not before; a fetch that fails is tried again after listRetry, not
// at every look; and one switched off isn't asked.
func TestKeepListsFreshFetchesWhatIsDue(t *testing.T) {
	autolistHome(t)
	r := newRelayList(t, "gpt-6")
	if err := Save(Provider{ID: "relay", Name: "Relay", Chat: r.srv.URL + "/v1", Key: "sk-relay", Models: []string{"gpt-6"}}); err != nil {
		t.Fatal(err)
	}
	other := newRelayList(t, "x-1")
	if err := Save(Provider{ID: "plain", Name: "Plain", Chat: other.srv.URL + "/v1", Key: "sk-plain"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		forgetListsTried()
	})
	now := time.Now()
	// never fetched: asked only when told
	if got := refreshDueLists(context.Background(), now); len(got) != 0 {
		t.Fatalf("asked %v with no list fetched", got)
	}
	refetchRelay(t, "relay")
	if r.asked.Load() != 1 || other.asked.Load() != 0 {
		t.Fatalf("lists asked: relay %d, plain %d", r.asked.Load(), other.asked.Load())
	}
	// fetched just now: not due for 6 hours
	r.set("gpt-7", "gpt-6", "llama-5")
	built := AllBuilt.Load()
	if got := refreshDueLists(context.Background(), now.Add(5*time.Hour)); len(got) != 0 {
		t.Fatalf("asked %v before its 6 hours", got)
	}
	// a look with nothing due asks no agent for its sign-in: All reads
	// each one's, the Claude keychain's `security` among them (#3185)
	if n := AllBuilt.Load() - built; n != 0 {
		t.Fatalf("a look with nothing due built All %d times", n)
	}
	got := refreshDueLists(context.Background(), now.Add(6*time.Hour+time.Minute))
	if !slices.Equal(got, []string{"relay"}) || r.asked.Load() != 2 {
		t.Fatalf("asked %v (%d times) after its 6 hours", got, r.asked.Load())
	}
	if ids := servedIDs(t, "relay"); !slices.Equal(ids, []string{"gpt-6"}) {
		t.Fatalf("exposed after the scheduled fetch: %v", ids)
	}
	if ms, _, _ := catalog.Live("relay"); len(ms) != 3 {
		t.Fatalf("the list kept: %v", ms)
	}

	// a vendor that fails is asked again after listRetry, not each minute
	r.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.asked.Add(1)
		http.Error(w, "down", http.StatusBadGateway)
	})
	late := now.Add(13 * time.Hour)
	refreshDueLists(context.Background(), late)
	n := r.asked.Load()
	if got := refreshDueLists(context.Background(), late.Add(time.Minute)); len(got) != 0 || r.asked.Load() != n {
		t.Fatalf("a list that failed a minute ago was asked again: %v", got)
	}
	if got := refreshDueLists(context.Background(), late.Add(listRetry)); !slices.Equal(got, []string{"relay"}) {
		t.Fatalf("a list that failed %s ago wasn't asked again: %v", listRetry, got)
	}

	// switched off: not asked
	if err := SetOff("relay", true); err != nil {
		t.Fatal(err)
	}
	if got := refreshDueLists(context.Background(), late.Add(2*listRetry)); len(got) != 0 {
		t.Fatalf("a provider switched off was asked: %v", got)
	}
}

// A Remote magpie's list follows the other magpie's with no schedule set
// (6igsteven on Discord, 10-24): a model listed there later, ZCode's
// GLM-5.3-Trial once its plugin read the gift, is served here after
// RemoteMagpieEvery, not only after Fetch models in the editor. A relay
// with no schedule is still asked only when told.
func TestRemoteMagpieListFollowsTheOtherMagpie(t *testing.T) {
	autolistHome(t)
	r := newRelayList(t, "zcode/GLM-5.2")
	if err := Save(Provider{ID: "office", Name: "Office", Preset: RemoteMagpiePreset, Chat: r.srv.URL, Key: "sk-magpie-office"}); err != nil {
		t.Fatal(err)
	}
	other := newRelayList(t, "x-1")
	if err := Save(Provider{ID: "plain", Name: "Plain", Chat: other.srv.URL + "/v1", Key: "sk-plain"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		forgetListsTried()
	})
	now := time.Now()
	if got := refreshDueLists(context.Background(), now); !slices.Equal(got, []string{"office"}) {
		t.Fatalf("asked %v, want [office]", got)
	}
	r.set("zcode/GLM-5.2", "zcode/GLM-5.3-Trial", "zcode/GLM-5.3-Flash-Trial")
	if got := refreshDueLists(context.Background(), now.Add(5*time.Minute)); len(got) != 0 {
		t.Fatalf("asked %v before %s", got, RemoteMagpieEvery)
	}
	if got := refreshDueLists(context.Background(), now.Add(11*time.Minute)); !slices.Equal(got, []string{"office"}) {
		t.Fatalf("asked %v after %s, want [office]", got, RemoteMagpieEvery)
	}
	if ids := servedIDs(t, "office"); !slices.Contains(ids, "zcode/GLM-5.3-Trial") || !slices.Contains(ids, "zcode/GLM-5.3-Flash-Trial") {
		t.Fatalf("served after the other MegaPie listed its trial models: %v", ids)
	}
	if other.asked.Load() != 0 {
		t.Fatalf("a relay with no schedule was asked %d times", other.asked.Load())
	}
	if p, _ := Find("office"); p.RefreshInterval() != RemoteMagpieEvery {
		t.Fatalf("a Remote MegaPie's schedule: %s, want %s", p.RefreshInterval(), RemoteMagpieEvery)
	}

}
