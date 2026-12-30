package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// deadKeys answers as #1772's mock did: a key starting with "dead" is
// out of its weekly allowance, in a 429 that names no reset unless resets
// says one; any other is served.
type deadKeys struct {
	mu   sync.Mutex
	keys []string
	// resets is put after the refusal's words, "" for nothing
	resets string
}

func (d *deadKeys) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.Copy(io.Discard, r.Body)
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	d.mu.Lock()
	d.keys = append(d.keys, key)
	d.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if strings.HasPrefix(key, "dead") {
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"message":"you have reached your weekly usage limit`+d.resets+`","type":"rate_limit_error"}}`)
		return
	}
	io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"glm-5.3-flash","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
}

func (d *deadKeys) took() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.keys
	d.keys = nil
	return out
}

func deadChain(t *testing.T, keys ...string) (*deadKeys, *Server) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	restingUntil.Lock()
	restingUntil.m, restingUntil.note = map[string]time.Time{}, map[string]Rest{}
	restingUntil.Unlock()
	t.Cleanup(func() {
		restingUntil.Lock()
		restingUntil.m, restingUntil.note = map[string]time.Time{}, map[string]Rest{}
		restingUntil.Unlock()
	})
	d := &deadKeys{}
	up := httptest.NewServer(d)
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "mockdead", Name: "mockdead", Chat: up.URL + "/v1", Models: []string{"glm-5.3-flash"}, Routing: provider.Ordered}
	p.Key = keys[0]
	for _, k := range keys[1:] {
		p.Keys = append(p.Keys, provider.KeyAccount{Key: k})
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return d, New()
}

func postDead(t *testing.T, srv *Server) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"mockdead/glm-5.3-flash","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

// #1772 (a fleet on four Ollama Cloud keys): every key out of its weekly
// allowance, each new request had asked each key again (the first twice)
// and answered 429 with no Retry-After, so a client that waits as told
// asked again at once. A key is held once it was refused so twice in a
// row (a single refusal may be a moment's, zoecats on Discord), and, its
// vendor naming no time, asked again a minute on, which Retry-After says.
func TestAllRestingAnswersFromRest(t *testing.T) {
	d, srv := deadChain(t, "dead-a", "dead-b")
	rec := postDead(t, srv)
	if rec.Code != 429 {
		t.Fatalf("first: %d %s", rec.Code, rec.Body)
	}
	if got := d.took(); strings.Join(got, ",") != "dead-a,dead-b" {
		t.Errorf("first request asked %v, want each key once", got)
	}
	if ra := rec.Header().Get("Retry-After"); ra != "" {
		t.Errorf("first: Retry-After %q, while each key is asked again at once", ra)
	}
	// each asked once more, the soonest back first, one a request as
	// every candidate resting has it (restLast)
	var again []string
	for i := 0; i < 2; i++ {
		if rec = postDead(t, srv); rec.Code != 429 {
			t.Fatalf("confirming: %d %s", rec.Code, rec.Body)
		}
		again = append(again, d.took()...)
	}
	if slices.Sort(again); strings.Join(again, ",") != "dead-a,dead-b" {
		t.Errorf("asked again %v, want each key once", again)
	}
	for i := 0; i < 2; i++ {
		rec = postDead(t, srv)
		if rec.Code != 429 {
			t.Fatalf("again: %d %s", rec.Code, rec.Body)
		}
		if got := d.took(); len(got) != 0 {
			t.Errorf("again: asked %v while every key rests", got)
		}
		ra, err := strconv.Atoi(rec.Header().Get("Retry-After"))
		if err != nil || ra < 50 || ra > int(fallbackCooldown/time.Second) {
			t.Errorf("again: Retry-After %q, want about %v", rec.Header().Get("Retry-After"), fallbackCooldown)
		}
		if !strings.Contains(rec.Body.String(), "weekly usage limit") {
			t.Errorf("again: the vendor's reason is gone: %s", rec.Body)
		}
	}
}

// Only a 429 or a 402 out of quota is answered from the rest: a 403 whose
// words read as quota (a key's plan, a region) is asked again as before,
// and so is a subscription account, whose resets may be spent for it.
func TestQuotaHeldOnlyForKeysOutOfAllowance(t *testing.T) {
	deadChain(t, "dead-a")
	srv := New()
	body := []byte(`{"error":{"message":"you have reached your weekly usage limit"}}`)
	key := candidate{p: provider.Provider{ID: "k1"}, rest: "k1"}
	srv.restAfter(&key, 429, nil, body)
	if holdsFor([]candidate{key}).all {
		t.Error("a key refused once is held: its retry isn't asked")
	}
	srv.restAfter(&key, 429, nil, body)
	if !holdsFor([]candidate{key}).all {
		t.Error("a key out of its allowance twice in a row isn't held")
	}
	forbidden := candidate{p: provider.Provider{ID: "k2"}, rest: "k2"}
	srv.restAfter(&forbidden, 403, nil, []byte(`{"error":{"message":"quota exceeded for this region"}}`))
	if holdsFor([]candidate{key, forbidden}).all {
		t.Error("a 403 held")
	}
	acct := candidate{p: provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: "a@b"}}, rest: "codex"}
	srv.restAfter(&acct, 429, nil, body)
	if holdsFor([]candidate{acct}).all {
		t.Error("an account held")
	}
	fresh := candidate{p: provider.Provider{ID: "k3"}, rest: "k3"}
	if holdsFor([]candidate{key, fresh}).all {
		t.Error("held with a key not resting")
	}
}

// #1772's providers.json named its first key in "keys" as well as in
// "key": each key is one candidate, asked once.
func TestFirstKeyListedTwiceAskedOnce(t *testing.T) {
	d, srv := deadChain(t, "dead-1", "dead-1", "dead-2", "ok-3")
	if rec := postDead(t, srv); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := d.took(); strings.Join(got, ",") != "dead-1,dead-2,ok-3" {
		t.Errorf("cold walk asked %v", got)
	}
}

// A chain whose last key is served walks past the dead ones once each.
func TestDeadChainWalksEachOnce(t *testing.T) {
	d, srv := deadChain(t, "dead-1", "dead-2", "ok-3")
	if rec := postDead(t, srv); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := d.took(); strings.Join(got, ",") != "dead-1,dead-2,ok-3" {
		t.Errorf("cold walk asked %v", got)
	}
	if rec := postDead(t, srv); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := d.took(); strings.Join(got, ",") != "ok-3" {
		t.Errorf("warm walk asked %v", got)
	}
}
