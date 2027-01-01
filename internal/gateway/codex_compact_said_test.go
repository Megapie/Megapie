package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCodexOwnCompactFailurePreservesBody(t *testing.T) {
	for _, path := range []string{"/responses/compact", "/responses"} {
		for _, b := range []string{"", "\n", "<html><head><title>502 Bad Gateway</title></head><body>cloudflare</body></html>"} {
			setup(t, provider.Chat, &fake{t: t})
			chatgpt(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
				io.WriteString(w, b)
			})
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", CodexPath+path, strings.NewReader(`{"model":"gpt-6-sol","stream":true,"input":[{"type":"message","role":"user","content":"remember this"},{"type":"compaction_trigger"}]}`))
			New().Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusBadGateway || rec.Body.String() != b {
				t.Errorf("%s %q: %d %q", path, b, rec.Code, rec.Body)
			}
		}
	}
}

// An error OpenAI says in words goes to Codex as it came.
func TestCodexOwnCompactErrorAsSaid(t *testing.T) {
	setup(t, provider.Chat, &fake{t: t})
	const said = `{"error":{"message":"busy now","type":"server_error"}}`
	chatgpt(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		io.WriteString(w, said)
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", CodexPath+"/responses/compact", strings.NewReader(`{"model":"gpt-6-sol","input":[{"type":"message","role":"user","content":"hi"}]}`))
	New().Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway || rec.Body.String() != said {
		t.Errorf("%d %q", rec.Code, rec.Body)
	}
}

func TestCodexCompactFailurePreservesBody(t *testing.T) {
	for _, b := range []string{"", "<html>bad gateway</html>", `{"error":{"message":"upstream overloaded","code":"overloaded"}}`} {
		f := &fake{t: t, refuse: func([]byte) (int, string) { return http.StatusBadGateway, b }}
		setup(t, provider.Responses, f)
		code, body := codexPost(t, compact404Request)
		if code != http.StatusBadGateway || body != b || f.calls != 1 {
			t.Errorf("%q: %d after %d requests: %q", b, code, f.calls, body)
		}
	}
}

func TestCodexCompactNoEndpointReturnsStatus(t *testing.T) {
	for _, status := range []int{http.StatusMethodNotAllowed, http.StatusNotImplemented} {
		f := &fake{t: t, refuse: func([]byte) (int, string) { return status, "" }}
		setup(t, provider.Responses, f)
		code, body := codexPost(t, compact404Request)
		if code != status || body != "" || f.calls != 1 {
			t.Errorf("%d: %d after %d requests: %q", status, code, f.calls, body)
		}
	}
}
