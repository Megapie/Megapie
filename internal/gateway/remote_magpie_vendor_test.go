package gateway

import (
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// fremontdango on Discord: a group of one model from two of a remote
// magpie's providers, made on the magpie that uses the remote, kept its
// conversations as if the two were one vendor, since both are the one
// remote magpie key here. The same group made on the remote itself
// doesn't. remoteVendors is the remote: a magpie serving m from two
// providers, "first/m" and "second/m", each answering "from <provider>",
// first out of its usage (429) while breaking is set.
type remoteVendors struct {
	srv      *httptest.Server
	mu       sync.Mutex
	tried    []string
	breaking bool
}

func (rv *remoteVendors) post(t *testing.T, s *Server, session string) (string, string) {
	t.Helper()
	rv.mu.Lock()
	rv.tried = nil
	rv.mu.Unlock()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"group/g","stream":true,"messages":[{"role":"user","content":"hi `+session+`"}]}`))
	req.Header.Set("x-session-id", session)
	s.Handler().ServeHTTP(rec, req)
	rv.mu.Lock()
	defer rv.mu.Unlock()
	return rec.Body.String(), strings.Join(rv.tried, ",")
}

func TestRemoteUpstream(t *testing.T) {
	remote := provider.Provider{ID: "office", Preset: provider.RemoteMagpiePreset, Key: "k"}
	plain := provider.Provider{ID: "openrouter", Key: "k"}
	for _, c := range []struct {
		p           provider.Provider
		model, want string
	}{
		{remote, "anthropic/claude-sonnet-4-5", "anthropic"},
		{remote, "openrouter/anthropic/claude-sonnet-4-5", "openrouter"},
		{remote, "group/fast", "group/fast"},
		{remote, "m", ""},
		{plain, "anthropic/claude-sonnet-4-5", ""},
	} {
		if got := remoteUpstream(c.p, c.model); got != c.want {
			t.Errorf("remoteUpstream(%s, %q) = %q, want %q", c.p.ID, c.model, got, c.want)
		}
	}
	a, b := candidate{p: remote, model: "first/m"}, candidate{p: remote, model: "second/m"}
	if a.who() != b.who() || a.vendor() == b.vendor() {
		t.Errorf("who %q %q, vendor %q %q: one key here, two vendors there", a.who(), b.who(), a.vendor(), b.vendor())
	}
	if !a.sameVendor(b.who(), "first/x") || a.sameVendor(b.who(), "second/m") || !a.sameVendor(b.who(), "") {
		t.Error("sameVendor")
	}
}
