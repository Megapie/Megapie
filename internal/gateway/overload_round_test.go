package gateway

import (
	"testing"
)

func TestNoRoundAfterOverload(t *testing.T) {
	fresh(t)
	overloaded := reply{529, "", `{"error":{"message":"Our servers are currently overloaded. Please try again later.","code":"server_is_overloaded"}}`}
	a := &scripted{replies: []reply{overloaded, {200, "", chatOK}}}
	b := &scripted{replies: []reply{overloaded}}
	c := &scripted{replies: []reply{{200, "", chatOK}}}
	threeGroup(t, a, b, c)
	code, body := postAs(t, New(), "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 529 || body != overloaded.body || a.n != 1 || b.n != 0 || c.n != 0 {
		t.Fatalf("%d %s (a %d, b %d, c %d)", code, body, a.n, b.n, c.n)
	}
}
