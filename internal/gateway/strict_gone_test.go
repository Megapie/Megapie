package gateway

import (
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Anifalak on Discord: a group of two Remote Magpie providers, each
// pinned to one account on the same remote by its X-Magpie-Account
// header, set to Stays: Strict. Once the account a conversation is on is
// gone (switched off, deleted, taken out of the group, or its member
// pinned to another account), Strict routed the conversation anew, and
// the same session id went on with another account. Set to refuse
// (Group.NoReroute), the conversation is refused with a 400 that says to
// start a new one, which the group routes as usual.

// goneVendor answers each request "from <who>", who being the account a
// request pins by X-Magpie-Account, else its key, and keeps who it was
// asked by.
type goneVendor struct {
	srv   *httptest.Server
	mu    sync.Mutex
	tried []string
}

// post sends a turn of the conversation session to group g, and says the
// status, the body and who the vendor was asked by.
func (v *goneVendor) post(t *testing.T, s *Server, session string) (int, string, string) {
	t.Helper()
	v.mu.Lock()
	v.tried = nil
	v.mu.Unlock()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"group/g","stream":true,"messages":[{"role":"user","content":"hi `+session+`"}]}`))
	req.Header.Set("x-session-id", session)
	s.Handler().ServeHTTP(rec, req)
	v.mu.Lock()
	defer v.mu.Unlock()
	return rec.Code, rec.Body.String(), strings.Join(v.tried, ",")
}

func TestPinOf(t *testing.T) {
	for _, c := range []struct {
		h    map[string]string
		want string
	}{
		{nil, ""},
		{map[string]string{"X-Magpie-Account": " a@example.com "}, "a@example.com"},
		{map[string]string{"x-magpie-account": "b"}, "b"},
		{map[string]string{"X-Other": "c"}, ""},
	} {
		if got := pinOf(provider.Provider{Headers: c.h}); got != c.want {
			t.Errorf("pinOf(%v) = %q, want %q", c.h, got, c.want)
		}
	}
}
