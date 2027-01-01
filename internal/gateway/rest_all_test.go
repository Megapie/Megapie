package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"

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

func postDead(t *testing.T, srv *Server, pin ...string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"mockdead/glm-5.3-flash","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	if len(pin) > 0 {
		req.Header.Set(AccountHeader, provider.KeyID(pin[0]))
	}
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestDirectKeysOnlyContactTheSelectedKey(t *testing.T) {
	d, srv := deadChain(t, "dead-a", "dead-b")
	rec := postDead(t, srv)
	if rec.Code != 429 {
		t.Fatalf("first: %d %s", rec.Code, rec.Body)
	}
	if got := d.took(); strings.Join(got, ",") != "dead-a" {
		t.Errorf("first request asked %v, want only dead-a", got)
	}
	if ra := rec.Header().Get("Retry-After"); ra != "" {
		t.Errorf("first: Retry-After %q, with no vendor header", ra)
	}
	for i := range 2 {
		next := postDead(t, srv)
		if got := d.took(); next.Code != 429 || next.Body.String() != rec.Body.String() || strings.Join(got, ",") != "dead-a" {
			t.Fatalf("request %d: %d %s asked %v", i+2, next.Code, next.Body, got)
		}
	}
	for i := 0; i < 2; i++ {
		rec = postDead(t, srv)
		if rec.Code != 429 {
			t.Fatalf("again: %d %s", rec.Code, rec.Body)
		}
		if got := d.took(); strings.Join(got, ",") != "dead-a" || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("again: asked %v, headers %v", got, rec.Header())
		}
		if !strings.Contains(rec.Body.String(), "weekly usage limit") {
			t.Errorf("again: the vendor's reason is gone: %s", rec.Body)
		}
	}
}

// #1772's providers.json named its first key in "keys" as well as in
// "key": each key is one candidate, asked once.
func TestFirstKeyListedTwiceAskedOnce(t *testing.T) {
	d, srv := deadChain(t, "dead-1", "dead-1", "dead-2", "ok-3")
	if rec := postDead(t, srv); rec.Code != 429 || !strings.Contains(rec.Body.String(), "weekly usage limit") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := d.took(); strings.Join(got, ",") != "dead-1" {
		t.Errorf("cold walk asked %v", got)
	}
}

func TestDeadChainStopsAtTheFirstKey(t *testing.T) {
	d, srv := deadChain(t, "dead-1", "dead-2", "ok-3")
	if rec := postDead(t, srv); rec.Code != 429 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := d.took(); strings.Join(got, ",") != "dead-1" {
		t.Errorf("cold walk asked %v", got)
	}
	if rec := postDead(t, srv, "ok-3"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "hi") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := d.took(); strings.Join(got, ",") != "ok-3" {
		t.Errorf("warm walk asked %v", got)
	}
}
