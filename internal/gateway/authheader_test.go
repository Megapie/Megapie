package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestAuthHeaderConflictPassesWithoutChangingLogin(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	type ask struct{ x, a, model string }
	var asked []ask
	const refusal = `{"error":{"type":"authentication_error","message":"鉴权 header， x-api-key 和 Authorization 不可以同时存在"}}`
	up := &adaptiveVendor{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Model string `json:"model"`
		}
		raw, _ := io.ReadAll(r.Body)
		json.Unmarshal(raw, &b)
		x, a := r.Header.Get("x-api-key"), r.Header.Get("Authorization")
		mu.Lock()
		asked = append(asked, ask{x, a, b.Model})
		mu.Unlock()
		if x != "" && a != "" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, refusal)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		up.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Anthropic: srv.URL, Models: []string{"claude-sonnet-4-5"}}); err != nil {
		t.Fatal(err)
	}
	code, body := post(t, "/v1/messages", `{"model":"relay/claude-sonnet-4-5","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`)
	if code != http.StatusUnauthorized || body != refusal {
		t.Fatalf("status %d: %s", code, body)
	}
	mu.Lock()
	got := append([]ask(nil), asked...)
	mu.Unlock()
	if len(got) != 1 || got[0] != (ask{"k", "Bearer k", "claude-sonnet-4-5"}) {
		t.Fatalf("asked %+v", got)
	}
	if p, _ := provider.Find("relay"); p.AuthHeader != "" {
		t.Fatalf("kept %q", p.AuthHeader)
	}
	code, body = post(t, "/v1/chat/completions", `{"model":"relay/claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}]}`)
	if code != http.StatusUnauthorized || !strings.Contains(body, "Authorization 不可以同时存在") {
		t.Fatalf("status %d: %s", code, body)
	}
	mu.Lock()
	got = append([]ask(nil), asked[1:]...)
	mu.Unlock()
	if len(got) != 1 || got[0] != (ask{"k", "Bearer k", "claude-sonnet-4-5"}) {
		t.Errorf("next turn asked %+v", got)
	}
}
