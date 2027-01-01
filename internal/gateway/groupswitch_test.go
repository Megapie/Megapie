package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// A routing group switched off is not in /v1/models, and a request to it
// is turned away saying it is off rather than sent to its members.
func TestSwitchedOffGroup(t *testing.T) {
	fresh(t)
	a, b := &keyed{}, &keyed{}
	serveOn(t, "pa", "ka", []string{"m"}, a)
	serveOn(t, "pb", "kb", []string{"m"}, b)
	orderedTestGroup(t, "m", "pa/m", "pb/m")
	off := false
	if err := provider.ConfigureGroup(provider.AutoGroupID("m"), nil, nil, &off); err != nil {
		t.Fatal(err)
	}
	s := New()
	code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 404 || !strings.Contains(body, "switched off") || len(a.tried) != 0 {
		t.Fatalf("to the group switched off: %d %s, tried %v", code, body, a.tried)
	}
	if len(b.tried) != 0 {
		t.Fatalf("the next member was asked: %v", b.tried)
	}
	code, body = postAs(t, s, "", `{"model":"pa/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, "from ka") {
		t.Fatalf("the member itself: %d %s", code, body)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/v1/models", nil))
	if strings.Contains(rec.Body.String(), `"auto/m"`) || !strings.Contains(rec.Body.String(), `"pa/m"`) {
		t.Fatalf("listed: %s", rec.Body.String())
	}
	// on again, it answers
	on := true
	if err := provider.ConfigureGroup(provider.AutoGroupID("m"), nil, nil, &on); err != nil {
		t.Fatal(err)
	}
	code, body = postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, "from ka") {
		t.Fatalf("on again: %d %s", code, body)
	}
}
