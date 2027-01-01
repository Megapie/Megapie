package gateway

import (
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestGroupReturnsBodyArrivalTimeoutOnce(t *testing.T) {
	fresh(t)
	first := &scripted{replies: []reply{{http.StatusBadRequest, "", bodyArrivalError}}}
	next := &scripted{replies: []reply{{http.StatusOK, "text/event-stream", chatStreamOK}}}
	scriptedOn(t, "commandcode", provider.Chat, first)
	scriptedOn(t, "b", provider.Chat, next)
	orderedTestGroup(t, "m", "commandcode/m", "b/m")

	s := New()
	code, body := postAs(t, s, "", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if code != http.StatusBadRequest || first.n != 1 || next.n != 0 || !strings.Contains(body, "The request body did not arrive in time.") {
		t.Fatalf("status %d, calls first=%d next=%d: %s", code, first.n, next.n, body)
	}
	route := s.trace.routes[len(s.trace.routes)-1]
	if len(route.Tries) != 1 {
		t.Fatalf("expected the timeout to end the request, got %+v", route.Tries)
	}
	if attempt := route.Tries[0]; attempt.Status != http.StatusBadRequest || attempt.Rest != nil {
		t.Fatalf("expected the timeout to stay with the first member, got %+v", attempt)
	}
}
