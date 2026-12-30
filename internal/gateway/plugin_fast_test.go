package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider/providertest"
)

// cursorUp is an upstream for the fake plugin that answers every chat and
// keeps what each was asked: its model and service_tier.
type cursorUp struct {
	mu   sync.Mutex
	asks []map[string]any
}

func (u *cursorUp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var q map[string]any
	b, _ := io.ReadAll(r.Body)
	json.Unmarshal(b, &q)
	u.mu.Lock()
	u.asks = append(u.asks, q)
	u.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, sse(`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`, `data: [DONE]`))
}

func (u *cursorUp) last(t *testing.T) map[string]any {
	t.Helper()
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.asks) == 0 {
		t.Fatal("the plugin asked its upstream nothing")
	}
	return u.asks[len(u.asks)-1]
}

// Cursor moved onto its 0.2.x plugin keeps the agent picker's Fast (#954)
// the built-in had (#1360): a model it says is fast is switched fast and
// reaches the plugin with service_tier priority, which it runs as Cursor's
// fast variant; another agent's request for it, and a size with no fast
// variant, go as they are.
func TestCursorPluginFastPick(t *testing.T) {
	t.Setenv("FAKE_FAST", "tier")
	up := &cursorUp{}
	movedFake(t, "cursor", up)
	if err := providertest.SetFastPick("opencode", "cursor/fake-opus@1m", true); err == nil || !strings.Contains(err.Error(), "no fast mode") {
		t.Fatalf("fake-opus@1m switched fast: %v", err)
	}
	if err := providertest.SetFastPick("opencode", "cursor/fake-opus@300k", true); err != nil {
		t.Fatal(err)
	}
	s := New()
	for _, a := range []struct{ name, path, body string }{
		{"chat", "/v1/chat/completions", `{"model":"cursor/fake-opus@300k","messages":[{"role":"user","content":"hi"}]}`},
		{"chat streamed", "/v1/chat/completions", `{"model":"cursor/fake-opus@300k","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{"responses", "/v1/responses", `{"model":"cursor/fake-opus@300k","input":"hi"}`},
		{"anthropic", "/v1/messages", `{"model":"cursor/fake-opus@300k","max_tokens":1024,"messages":[{"role":"user","content":"hi"}]}`},
	} {
		r := postFrom(t, s, "opencode", a.path, a.body)
		if q := up.last(t); q["service_tier"] != "priority" || q["model"] != "fake-opus@300k" {
			t.Errorf("%s: Cursor's plugin was asked %v %v", a.name, q["model"], q["service_tier"])
		}
		if len(r.Tries) != 1 || !r.Tries[0].Fast {
			t.Errorf("%s: tries %+v", a.name, r.Tries)
		}
		r = postFrom(t, s, "codex", a.path, a.body)
		if q := up.last(t); q["service_tier"] != nil || r.Tries[0].Fast {
			t.Errorf("%s: another agent's request went fast: %v %+v", a.name, q["service_tier"], r.Tries)
		}
	}
}
