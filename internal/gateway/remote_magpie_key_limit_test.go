package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestRemoteMagpieReturnsOnlyTheAffectedModelsError(t *testing.T) {
	spent := `{"type":"error","error":{"type":"rate_limit_error","message":"You've hit your session limit · resets 8:10pm (America/Los_Angeles)"}}`
	var rejected atomic.Int32
	cc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rejected.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, spent)
	}))
	t.Cleanup(cc.Close)
	var asked atomic.Int32
	q := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		asked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"fast","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`)
	}))
	t.Cleanup(q.Close)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for _, p := range []provider.Provider{
		{ID: "cc", Name: "Claude Code", Key: "k1", Models: []string{"claude-opus-5-5"}, Anthropic: cc.URL},
		{ID: "qd", Name: "Qoder", Key: "k2", Models: []string{"fast"}, Chat: q.URL},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	remote := httptest.NewServer(New().Handler())
	t.Cleanup(remote.Close)
	id, err := provider.Add(provider.Provider{ID: "office", Name: "Remote MegaPie", Preset: provider.RemoteMagpiePreset, Chat: strings.TrimPrefix(remote.URL, "http://")})
	if err != nil {
		t.Fatal(err)
	}
	office, _ := provider.Find(id)
	if _, err := office.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	send := func(model string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
		rec := httptest.NewRecorder()
		New().Handler().ServeHTTP(rec, req)
		return rec
	}
	if rec := send(id + "/cc/claude-opus-5-5"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("Claude Code out of its session limit there: %d %s; want its 429", rec.Code, rec.Body.String())
	}
	rec := send(id + "/qd/fast")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello") {
		t.Fatalf("Qoder there, after Claude Code's 429: %d %s; want Qoder's answer", rec.Code, rec.Body.String())
	}
	if asked.Load() != 1 {
		t.Errorf("Qoder was asked %d times; want once", asked.Load())
	}
	if rec := send(id + "/cc/claude-opus-5-5"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("Claude Code asked again: %d %s; want its 429", rec.Code, rec.Body.String())
	}
	if rec := send(id + "/cc/claude-opus-5-5"); rec.Code != 429 || !strings.Contains(rec.Body.String(), "session limit") || rejected.Load() != 3 {
		t.Errorf("got %d after %d upstream calls: %s", rec.Code, rejected.Load(), rec.Body.String())
	}
}

func TestAnotherMagpieAddedByHandReturnsOnlyTheAffectedModelsError(t *testing.T) {
	t.Run("asked there", func(t *testing.T) { anotherMagpieAddedByHand(t, false) })
	t.Run("already refused there", func(t *testing.T) { anotherMagpieAddedByHand(t, true) })
}

func anotherMagpieAddedByHand(t *testing.T, prior bool) {
	clineRestsCleared(t)
	spent := `{"type":"error","error":{"type":"rate_limit_error","message":"You've hit your session limit · resets 8:10pm (America/Los_Angeles)"}}`
	var rejected atomic.Int32
	cc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rejected.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, spent)
	}))
	t.Cleanup(cc.Close)
	var asked atomic.Int32
	q := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		asked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"fast","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`)
	}))
	t.Cleanup(q.Close)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for _, p := range []provider.Provider{
		{ID: "cc", Name: "Claude Code", Key: "k1", Models: []string{"claude-opus-5-5"}, Anthropic: cc.URL},
		{ID: "qd", Name: "Qoder", Key: "k2", Models: []string{"fast"}, Chat: q.URL},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	remote := httptest.NewServer(New().Handler())
	t.Cleanup(remote.Close)
	// as it is added by hand: an OpenAI-compatible endpoint, a key, the
	// other magpie's model ids
	if err := provider.Save(provider.Provider{ID: "rm", Name: "Remote MegaPie", Key: "k3", Chat: remote.URL + "/v1",
		Models: []string{"cc/claude-opus-5-5", "qd/fast"}}); err != nil {
		t.Fatal(err)
	}
	send := func(model string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
		rec := httptest.NewRecorder()
		New().Handler().ServeHTTP(rec, req)
		return rec
	}
	var before int32
	if prior {
		for range 3 {
			if rec := send("cc/claude-opus-5-5"); rec.Code != 429 || !strings.Contains(rec.Body.String(), "session limit") {
				t.Fatalf("local: %d %s", rec.Code, rec.Body.String())
			}
		}
		before = 3
		if rejected.Load() != before {
			t.Fatalf("got %d, want 3 calls", rejected.Load())
		}
	}
	if rec := send("rm/cc/claude-opus-5-5"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("Claude Code out of its session limit there: %d %s; want its 429", rec.Code, rec.Body.String())
	}
	rec := send("rm/qd/fast")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello") {
		t.Fatalf("Qoder there, after Claude Code's 429: %d %s; want Qoder's answer", rec.Code, rec.Body.String())
	}
	if asked.Load() != 1 {
		t.Errorf("Qoder was asked %d times; want once", asked.Load())
	}
	if rec := send("rm/cc/claude-opus-5-5"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("Claude Code asked again: %d %s; want its 429", rec.Code, rec.Body.String())
	}
	if rec := send("rm/cc/claude-opus-5-5"); rec.Code != 429 || !strings.Contains(rec.Body.String(), "session limit") || rejected.Load() != before+3 {
		t.Errorf("got %d after %d upstream calls: %s", rec.Code, rejected.Load()-before, rec.Body.String())
	}
	rec = send("rm/qd/fast")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello") {
		t.Fatalf("Qoder there, after repeated limits: %d %s; want Qoder's answer", rec.Code, rec.Body.String())
	}
	if asked.Load() != 2 {
		t.Errorf("Qoder was asked %d times; want twice", asked.Load())
	}
}

// The marker comes by wire: the other magpie's keyLimited answers a 429
// with remoteKeyLimitHeader, and what reaches restAfterMarked here is what
// the relay kept of the upstream reply. The key's own limit there rests
// the whole remote, not the model it was asked for — the opposite of that
// model's own rate limit, which rests it alone
// (TestRemoteMagpieQuotaRestsTheModel). So asked again, the remote's
// models are behind the next member, neither of them asked.
func TestRemoteMagpieKeyLimitRestsTheRemote(t *testing.T) {
	fresh(t)
	forgetSinks(t)
	var mu sync.Mutex
	var asked []string
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		asked = append(asked, req.Model)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if req.Model == "glm/glm-5" {
			// what keyLimited answers with: its 429 names when the key
			// resets, and marks itself the key's own
			w.Header().Set(remoteKeyLimitHeader, "2026-10-19T00:00:00Z")
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"gateway key over its request budget","type":"rate_limit_error"}}`)
			return
		}
		if req.Model == "kimi/kimi-k3" {
			// that model's own rate limit there, no marker: rests alone
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"rate limit exceeded, slow down"}}`)
			return
		}
		io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"from `+req.Model+`"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(remote.Close)
	if err := provider.Save(provider.Provider{ID: "office", Name: "Office", Preset: provider.RemoteMagpiePreset, Key: "k",
		Chat: remote.URL + "/v1", Models: []string{"kimi/kimi-k3", "glm/glm-5", "qwen/qwen-3"}}); err != nil {
		t.Fatal(err)
	}
	other := &keyed{}
	serveOn(t, "other", "ko", []string{"m"}, other)
	// kimi's model-only 429 rests kimi alone so glm is still tried; glm's
	// timed key limit then rests the remote whole, skipping qwen in the same
	// turn (#10022) and falling straight to other/m.
	if err := provider.SaveGroup(provider.Group{Name: "G", Members: []string{"office/kimi/kimi-k3", "office/glm/glm-5", "office/qwen/qwen-3", "other/m"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	s := New()
	// neither of the remote's models answers: the turn goes to the next
	// member
	if code, body := postAs(t, s, "", `{"model":"group/g","messages":[{"role":"user","content":"hi"}]}`); code != 200 || !strings.Contains(body, "from ko") {
		t.Fatalf("the remote's key limit and its model's rate limit: %d %s", code, body)
	}
	mu.Lock()
	firstAsked := slices.Clone(asked)
	mu.Unlock()
	if want := []string{"kimi/kimi-k3", "glm/glm-5"}; !slices.Equal(firstAsked, want) {
		t.Errorf("first turn asked %v; want %v", firstAsked, want)
	}
	// the key's own limit there rests the remote whole; kimi's own rate
	// limit rests kimi alone
	if _, ok := restOf("office"); !ok {
		t.Errorf("the key's own limit there didn't rest the remote whole: %v", rests())
	}
	if r, ok := restOf("office/glm/glm-5"); ok {
		t.Errorf("the key's own limit rested glm alone: %+v %v", r, rests())
	}
	if _, ok := restOf("office/kimi/kimi-k3"); !ok {
		t.Errorf("kimi's own rate limit there didn't rest kimi alone: %v", rests())
	}
	// asked again, the remote sits out whole: neither model is
	mu.Lock()
	asked = nil
	mu.Unlock()
	if code, body := postAs(t, s, "", `{"model":"group/g","messages":[{"role":"user","content":"hi"}]}`); code != 200 || !strings.Contains(body, "from ko") || len(asked) != 0 {
		t.Fatalf("the remote's models were asked %v after its key limit: %d %s", asked, code, body)
	}
}

// The other magpie's key-limit marker is read here, not passed on: a
// magpie that asks this one would read it as this magpie's own key limit
// and rest all of this one, every provider behind it, for one key there
// (#2791). The agent gets the 429 without the marker or magpie's own
// note of it.
func TestRemoteMagpieKeyLimitMarkerStaysHere(t *testing.T) {
	fresh(t)
	forgetSinks(t)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(remoteKeyLimitHeader, "2026-10-19T00:00:00Z")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"message":"gateway key over its request budget","type":"rate_limit_error"}}`)
	}))
	t.Cleanup(remote.Close)
	if err := provider.Save(provider.Provider{ID: "office", Name: "Office", Preset: provider.RemoteMagpiePreset, Key: "k",
		Chat: remote.URL + "/v1", Models: []string{"glm/glm-5"}}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"office/glm/glm-5","messages":[{"role":"user","content":"hi"}]}`)))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, h := range []string{remoteKeyLimitHeader, keyLimitThereHeader} {
		if v := rec.Header().Get(h); v != "" {
			t.Errorf("the agent's reply carries %s: %q", h, v)
		}
	}
}
