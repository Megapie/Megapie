package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"
)

type unreadRelayGroup struct{ s *Server }

// ask sends turn n of session sess, and says who answered: "codex" or
// "relay".
func (g *unreadRelayGroup) ask(t *testing.T, sess string, n int) string {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(responsesTurn(n)))
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	req.Header.Set("session_id", sess)
	g.s.Handler().ServeHTTP(rec, req)
	switch body := rec.Body.String(); {
	case strings.Contains(body, "pong"):
		return "codex"
	case strings.Contains(body, "hello"):
		return "relay"
	default:
		t.Fatalf("turn %d of %s: %d %s", n, sess, rec.Code, body)
	}
	return ""
}
