package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// downThenUp is an Anthropic Messages upstream that refuses with a 429
// while down is set, and otherwise answers as cacheWriter does, writing
// the whole prompt to its cache.
type downThenUp struct {
	cacheWriter
	mu    sync.Mutex
	down  bool
	asked int
}

func (d *downThenUp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	down := d.down
	d.asked++
	d.mu.Unlock()
	if down {
		io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"rate limited"}}`)
		return
	}
	d.cacheWriter.ServeHTTP(w, r)
}

func TestLegacyFallbackDoesNotMoveTheConversation(t *testing.T) {
	const (
		first = `{"model":"main/m","messages":[{"role":"user","content":"hi"}]}`
		again = `{"model":"main/m","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"yo"},{"role":"user","content":"more"}]}`
		tool  = `{"model":"main/m","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"ls","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"a.go"}]}`
	)
	for _, c := range []struct {
		name     string
		next     string
		mainBack bool
		mode     string
	}{
		{"next turn, main ready", again, true, ""},
		{"next turn, main ready, session", again, true, provider.AffinitySession},
		{"within the turn, main ready", tool, true, ""},
		{"next turn, main unavailable", again, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh(t)
			main := &downThenUp{cacheWriter: cacheWriter{wrote: 3000}, down: true}
			spare := &downThenUp{cacheWriter: cacheWriter{wrote: 3000}}
			mu, su := httptest.NewServer(main), httptest.NewServer(spare)
			t.Cleanup(mu.Close)
			t.Cleanup(su.Close)
			for _, p := range []provider.Provider{
				{ID: "main", Name: "Main", Key: "main-key", Models: []string{"m"}, Anthropic: mu.URL + "/v1", Fallback: []string{"spare/s"}, Affinity: c.mode},
				{ID: "spare", Name: "Spare", Key: "spare-key", Models: []string{"s"}, Anthropic: su.URL + "/v1"},
			} {
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			s := New()
			if code, body := postAs(t, s, "s1", first); code != 429 || !strings.Contains(body, "rate limited") || main.asked != 1 || spare.asked != 0 {
				t.Fatalf("first turn %d %s, asked %d/%d", code, body, main.asked, spare.asked)
			}
			if c.mainBack {
				main.mu.Lock()
				main.down = false
				main.mu.Unlock()
			}
			code, body := postAs(t, s, "s1", c.next)
			if main.asked != 2 || spare.asked != 0 || c.mainBack && (code != 200 || !strings.Contains(body, "from main-key")) || !c.mainBack && (code != 429 || !strings.Contains(body, "rate limited")) {
				t.Fatalf("next request %d %s, asked %d/%d", code, body, main.asked, spare.asked)
			}
			if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].ID != "main" || r.Tries[0].Rest != nil {
				t.Fatalf("tries: %+v", r.Tries)
			}
		})
	}
}

func TestGroupRateLimitLeavesTheNextTurnInOrder(t *testing.T) {
	fresh(t)
	const (
		first = `{"model":"group/auto-m","messages":[{"role":"user","content":"hi"}]}`
		again = `{"model":"group/auto-m","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"yo"},{"role":"user","content":"more"}]}`
	)
	a := &downThenUp{cacheWriter: cacheWriter{wrote: 3000}, down: true}
	b := &downThenUp{cacheWriter: cacheWriter{wrote: 3000}}
	au, bu := httptest.NewServer(a), httptest.NewServer(b)
	t.Cleanup(au.Close)
	t.Cleanup(bu.Close)
	for _, p := range []provider.Provider{
		{ID: "pa", Name: "A", Key: "a-key", Models: []string{"m"}, Anthropic: au.URL + "/v1"},
		{ID: "pb", Name: "B", Key: "b-key", Models: []string{"m"}, Anthropic: bu.URL + "/v1"},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "m", "pa/m", "pb/m")
	s := New()
	if code, body := postAs(t, s, "s1", first); code != 429 || b.asked != 0 || a.asked != 1 || !strings.Contains(body, "rate limited") {
		t.Fatalf("first turn %d %s, want the rate limit", code, body)
	}
	a.mu.Lock()
	a.down = false
	a.mu.Unlock()
	code, body := postAs(t, s, "s1", again)
	if code != 200 || !strings.Contains(body, "from a-key") {
		t.Fatalf("next turn %d %s, want a's answer", code, body)
	}
	if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].ID != "pa" || a.asked != 2 || b.asked != 0 {
		t.Fatalf("ordered tries: %+v, %d/%d", r.Tries, a.asked, b.asked)
	}
}
