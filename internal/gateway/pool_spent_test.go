package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// poolSpentSaid is a relay's 503, word for word as CyberCaius quoted it on
// Discord (the user's name XXX as they wrote it), once every account it
// has for the user is out of its allowance.
const poolSpentSaid = `auth_unavailable: key-router: no primary or access account of user "XXX" is available for model gpt-6.2-sol (quota exhausted, cooling down or disabled) (providers=codex, model=gpt-6.2-sol)`

func poolSpentBody() string {
	b, _ := json.Marshal(map[string]any{"error": map[string]any{"message": poolSpentSaid, "type": "server_error", "code": "internal_server_error"}})
	return string(b)
}

// The relay's words are an allowance used up, whatever status they come
// with, and the model's alone, as its cooled-down credentials are.
func TestPoolSpentIsTheModelsQuota(t *testing.T) {
	for _, status := range []int{503, 500, 429} {
		if got := failure(status, []byte(poolSpentBody())); got != failQuota {
			t.Errorf("%d reads as %q, want %q", status, got, failQuota)
		}
	}
	assertGroupError(t, 503, poolSpentBody(), false)
	// an outage in like words is still an outage
	for _, msg := range []string{
		"no account is available for model gpt-6.2-sol right now, the upstream is down",
		`当前模型 gpt-6.2-sol 负载已经达到上限，请稍后重试`,
	} {
		if got := failure(503, []byte(`{"error":{"message":"`+msg+`"}}`)); got != failOther {
			t.Errorf("%q reads as %q", msg, got)
		}
	}
}

func TestSpentIsntToldAsPassing(t *testing.T) {
	for _, c := range []struct {
		status int
		msg    string
		code   string
	}{
		{503, "ChatGPT Team: " + poolSpentSaid, "insufficient_quota"},
		{429, "ChatGPT Team: " + poolSpentSaid, "insufficient_quota"},
		{429, "Relay: You exceeded your current quota, please check your plan and billing details.", "insufficient_quota"},
		{429, "Relay: Too many requests", "rate_limit_exceeded"},
		{503, "Relay: no account is available for model gpt-6.2-sol right now", "server_error"},
		{503, "Relay: 当前模型 gpt-6.2-sol 负载已经达到上限，请稍后重试", "server_error"},
	} {
		if got := responsesCodeFor(c.status, c.msg); got != c.code {
			t.Errorf("%d %q: code %q, want %q", c.status, c.msg, got, c.code)
		}
		checkUnchangedMessage(t, c.status, c.msg)
	}
}

func TestPoolSpentEndsTheTurn(t *testing.T) {
	quietFast(t)
	for _, c := range []struct{ name, path, body, agent string }{
		{"Codex", "/v1/responses", `{"model":"team/gpt-6.2-sol","stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}]}`, "codex_cli_rs/0.150.0 (Mac OS 26.2.0; arm64)"},
		{"Chat", "/v1/chat/completions", `{"model":"team/gpt-6.2-sol","stream":true,"messages":[{"role":"user","content":"hi"}]}`, "pi/0.90.0"},
		{"Claude Code", "/v1/messages", `{"model":"team/gpt-6.2-sol","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, "claude-cli/2.1.90 (external, cli)"},
	} {
		for _, slow := range []time.Duration{0, 150 * time.Millisecond} {
			t.Run(c.name+" "+slow.String(), func(t *testing.T) {
				fresh(t)
				var asked atomic.Int32
				up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					io.Copy(io.Discard, r.Body)
					asked.Add(1)
					time.Sleep(slow)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusServiceUnavailable)
					io.WriteString(w, poolSpentBody())
				}))
				defer up.Close()
				if err := provider.Save(provider.Provider{ID: "team", Name: "ChatGPT Team", Responses: up.URL + "/v1", Key: "k", Models: []string{"gpt-6.2-sol"}}); err != nil {
					t.Fatal(err)
				}
				s := New()
				for i := range 4 {
					rec := httptest.NewRecorder()
					req := httptest.NewRequest("POST", c.path, strings.NewReader(c.body))
					req.Header.Set("User-Agent", c.agent)
					s.Handler().ServeHTTP(rec, req)
					said := rec.Body.String()
					if asked.Load() != int32(i+1) {
						t.Fatalf("call %d sent %d times", i+1, asked.Load())
					}
					if rec.Code != 503 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") || strings.Contains(said, ": keepalive") {
						t.Errorf("status %d: %s", rec.Code, said)
					}
					e := gjson.Get(said, "error")
					if e.Get("message").String() != poolSpentSaid || e.Get("type").String() != "server_error" || c.name != "Claude Code" && e.Get("code").String() != "internal_server_error" {
						t.Fatalf("changed error: %s", said)
					}

				}
			})
		}
	}
}
