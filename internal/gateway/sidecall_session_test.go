package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/usage"
)

// Only magpie's internal asks may read the attribution context, and an ask
// that names its own session keeps it
func TestSideCallSessionContextIsScoped(t *testing.T) {
	fresh(t)
	h := http.Header{}
	h.Set(SessionHeader, "parent-session")
	h.Set("X-Claude-Code-Session-Id", "parent-native")
	ctx := withAdviseFor(t.Context(), h)
	// a search made inside an advisor call, whose own request carries no
	// session, is still the asking request's
	if f, _ := withAdviseFor(ctx, http.Header{}).Value(adviseForKey{}).(adviseFor); f.session != "parent-session" || f.native != "parent-native" {
		t.Errorf("a nested side call's session = %+v, want the asking request's", f)
	}
	for _, agent := range []string{AdvisorAgent, "ordinary-client", AdvisorAgent + " extra"} {
		t.Run(agent, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(ctx)
			r.Header.Set("User-Agent", agent)
			want := "parent-session"
			if agent == "ordinary-client" || agent == AdvisorAgent+" extra" {
				want = ""
			}
			if got, _ := advisedFor(r); got != want {
				t.Errorf("attributed session %q, want %q", got, want)
			}
			if sessionOf(r.Header) != "" || stickKey("group/r", r.Header, nil) != stickKey("group/r", http.Header{}, nil) {
				t.Fatal("attribution changed session headers or affinity")
			}
			r.Header.Set(SessionHeader, "own-session")
			s := New()
			route := s.trace.beginFor(r, Route{Session: "own-session"})
			if route.Session != "own-session" {
				t.Errorf("explicit route session %q", route.Session)
			}
			appendUsage(r, usage.Record{Time: time.Now(), RouteID: route.ID, Session: "own-session", NativeSession: "own-native"})
			rows, _ := loggedRows(t)
			for _, row := range rows {
				if row.RouteID == route.ID && (row.Session != "own-session" || row.NativeSession != "own-native") {
					t.Errorf("explicit usage session %q, native %q", row.Session, row.NativeSession)
				}
			}
		})
	}
}
