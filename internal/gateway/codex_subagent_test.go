package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// chatgptSeen stands in for the ChatGPT backend, noting each request's
// account and model.
type chatgptSeen struct {
	mu     sync.Mutex
	models []string
}

func (c *chatgptSeen) asked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.models...)
}

// codexSubagentSetup is Codex signed in to ChatGPT with another account on
// in magpie, both serving gpt-5.5 and gpt-6-astra, and the ChatGPT backend
// a fake noting what it was asked.
func codexSubagentSetup(t *testing.T) *chatgptSeen {
	t.Helper()
	codexSignedIn(t, "spare@example.com")
	home, _ := os.UserHomeDir()
	os.WriteFile(filepath.Join(home, ".codex", "models_cache.json"), []byte(`{"etag":"\"v1\"","models":[
		{"slug":"gpt-5.5","display_name":"GPT-5.5","visibility":"list","priority":1,"context_window":272000},
		{"slug":"gpt-6-astra","display_name":"GPT-6 Astra","visibility":"list","priority":2,"context_window":272000}]}`), 0o644)
	provider.ForgetAccounts()
	c := &chatgptSeen{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.HasSuffix(r.URL.Path, "/responses") {
			w.WriteHeader(404)
			return
		}
		c.mu.Lock()
		c.models = append(c.models, modelOf(b))
		c.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r1","model":"`+modelOf(b)+`"}}`,
			`data: {"type":"response.output_text.delta","delta":"on it"}`,
			`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`))
	}))
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	return c
}

// codexAsks is a request of Codex's, a subagent's when kind is
// collab_spawn, a lead's when it is "".
func codexAsks(s *Server, model, kind, input string) *httptest.ResponseRecorder {
	return codexAsksIn(s, "worker-1", model, kind, input)
}

// codexAsksIn is codexAsks from the thread session.
func codexAsksIn(s *Server, session, model, kind, input string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	body := `{"model":"` + model + `","stream":true,"input":[` + input + `]}`
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	req.Header.Set("chatgpt-account-id", "acct-1")
	req.Header.Set("User-Agent", "codex_cli_rs/0.159.0 (Mac OS 26.2.0; arm64)")
	req.Header.Set("session_id", session)
	if kind != "" {
		req.Header.Set("x-openai-subagent", kind)
		req.Header.Set("x-codex-parent-thread-id", "lead-1")
	}
	s.Handler().ServeHTTP(rec, req)
	return rec
}
