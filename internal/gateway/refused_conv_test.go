package gateway

import (
	"net/http/httptest"
	"strings"
)

// askConv sends Claude Code's turn of the conversation session names,
// its user's words said.
func askConv(s *Server, session string, said ...string) (int, string) {
	var ms []string
	for i, w := range said {
		if i > 0 {
			ms = append(ms, `{"role":"assistant","content":"done"}`)
		}
		ms = append(ms, `{"role":"user","content":`+quote(w)+`}`)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"auto/grok-4.7","max_tokens":10,"stream":true,"messages":[`+strings.Join(ms, ",")+`]}`))
	req.Header.Set("x-claude-code-session-id", session)
	s.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}
