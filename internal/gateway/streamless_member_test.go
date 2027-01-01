package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// A member that answers a stream request with a whole JSON reply is asked
// once, and the client is told it did not stream. A client that asked for
// one body gets that whole reply.
func TestStreamlessMemberIsAskedOnce(t *testing.T) {
	for _, c := range []struct {
		name  string
		query string
		code  int
		says  string
	}{
		{"whole", ``, 200, "hello"},
		{"stream", `"stream":true,`, 502, "did not stream"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh(t)
			a := &scripted{replies: []reply{{200, "application/json", chatOK}}}
			b := &scripted{replies: []reply{{200, "application/json", chatOK}}}
			scriptedOn(t, "a", provider.Chat, a)
			scriptedOn(t, "b", provider.Chat, b)
			orderedTestGroup(t, "m", "a/m", "b/m")
			s := New()
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"auto/m","max_tokens":50,`+c.query+`"messages":[{"role":"user","content":"hi"}]}`))
			s.Handler().ServeHTTP(rec, req)
			if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.says) {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
			if a.n != 1 || b.n != 0 {
				t.Errorf("asked a %d times and b %d", a.n, b.n)
			}
		})
	}
}

// A streamless member's failure stays with the client. The next member is
// not asked.
func TestStreamlessMemberDoesNotAskTheNextMember(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{200, "application/json", chatOK}}}
	b := &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}
	scriptedOn(t, "a", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	s := New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"auto/m","max_tokens":50,"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 502 || !strings.Contains(rec.Body.String(), "did not stream") || strings.Contains(rec.Body.String(), "from b") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if a.n != 1 || b.n != 0 {
		t.Errorf("asked a %d times and b %d", a.n, b.n)
	}
}
