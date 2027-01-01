package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// upstreamFailed400 is a relay's own word that the provider behind it
// turned the request away. The refusal goes to the client, and the seat
// rests for nothing.
const upstreamFailed400 = `{"error":{"message":"sub2api: Upstream request failed","type":"upstream_error"}}`

// A relay answering 400 "Upstream request failed" returns that error.
// The next member is not asked, and the next request asks the same member.
func TestGroupReturnsARelaysUpstreamFailed(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{400, "", upstreamFailed400}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	scriptedOn(t, "a", provider.Responses, a)
	scriptedOn(t, "b", provider.Chat, b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	s := New()
	code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 400 || !strings.Contains(body, "Upstream request failed") || strings.Contains(body, "hello") || a.n != 1 || b.n != 0 {
		t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.n)
	}
	r := s.trace.routes[len(s.trace.routes)-1]
	if len(r.Tries) != 1 || r.Tries[0].Status != 400 {
		t.Fatalf("tries %+v", r.Tries)
	}
	if rest := r.Tries[0].Rest; rest != nil {
		t.Fatalf("a relay's upstream failure was to rest nobody: %+v", r.Tries[0].Rest)
	}

	code, body = postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 400 || !strings.Contains(body, "Upstream request failed") || a.n != 2 || b.n != 0 {
		t.Fatalf("next: %d %s (a %d, b %d)", code, body, a.n, b.n)
	}
}
