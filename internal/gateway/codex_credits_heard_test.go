package gateway

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// heardUsage is creditsUsage for Codex accounts whose credits are known
// only from what their replies say (noteCodexCredits) or set: their
// /wham/usage reading tells none. It returns the set, by lower-cased user.
func heardUsage(t *testing.T, used map[string]float64) *sync.Map {
	t.Helper()
	var heard sync.Map
	oldA, oldN := allowances, noteCodexCredits
	t.Cleanup(func() { allowances, noteCodexCredits = oldA, oldN })
	noteCodexCredits = func(agent, user string, on bool) { heard.Store(strings.ToLower(user), on) }
	allowances = func(string) map[string]provider.Allowance {
		out := map[string]provider.Allowance{}
		for u, n := range used {
			c, _ := heard.Load(strings.ToLower(u))
			on, _ := c.(bool)
			out[u] = provider.Allowance{
				{Used: n, Resets: time.Now().Add(2 * time.Hour), Span: 5 * time.Hour, Credits: on},
				{Used: n, Resets: time.Now().Add(3 * 24 * time.Hour), Span: 7 * 24 * time.Hour, Credits: on},
			}
		}
		return out
	}
	return &heard
}

func TestCodexCreditsHeardOnTheRefusal(t *testing.T) {
	t.Run("routed", func(t *testing.T) {
		codexSignedIn(t, "spare@example.com")
		b := newResetBackend(t, "acct-1")
		b.credits["acct-1"], b.edge["acct-1"], b.sayCredits = true, 1, true
		heardUsage(t, map[string]float64{"me@example.com": 100, "spare@example.com": 20})
		if err := provider.SetRouting("codex", provider.Ordered); err != nil {
			t.Fatal(err)
		}
		srv := New()
		b.checkDirectLimit(t, srv, 1)
	})
	t.Run("relayed", func(t *testing.T) {
		codexSignedIn(t)
		b := newResetBackend(t, "acct-1")
		b.credits["acct-1"], b.edge["acct-1"], b.sayCredits = true, 1, true
		heardUsage(t, map[string]float64{"me@example.com": 100})
		b.checkDirectLimit(t, New(), 1)
	})
	t.Run("credits on both refusals", func(t *testing.T) {
		codexSignedIn(t)
		b := newResetBackend(t, "acct-1")
		b.credits["acct-1"], b.edge["acct-1"], b.sayCredits = true, 2, true
		heardUsage(t, map[string]float64{"me@example.com": 100})
		srv := New()
		b.checkDirectLimit(t, srv, 1)
		b.checkDirectLimit(t, srv, 2)
	})
	t.Run("says none", func(t *testing.T) {
		codexSignedIn(t, "spare@example.com")
		b := newResetBackend(t, "acct-1")
		b.sayCredits = true
		heardUsage(t, map[string]float64{"me@example.com": 100, "spare@example.com": 20})
		if err := provider.SetRouting("codex", provider.Ordered); err != nil {
			t.Fatal(err)
		}
		srv := New()
		b.checkDirectLimit(t, srv, 1)
	})
}

func TestCodexNewRequestWithCredits(t *testing.T) {
	t.Run("routed", func(t *testing.T) {
		codexSignedIn(t, "spare@example.com")
		b := newResetBackend(t, "acct-1")
		heard := heardUsage(t, map[string]float64{"me@example.com": 100, "spare@example.com": 20})
		if err := provider.SetRouting("codex", provider.Ordered); err != nil {
			t.Fatal(err)
		}
		srv := New()
		b.checkDirectLimit(t, srv, 1)
		b.mu.Lock()
		b.tried, b.credits["acct-1"] = nil, true
		b.mu.Unlock()
		heard.Store("me@example.com", true)
		provider.NoteCodexCredits("codex", "me@example.com", false) // what another test left
		provider.NoteCodexCredits("codex", "me@example.com", true)
		if code, body := resetPost(t, srv); code != 200 || !strings.Contains(body, "pong") {
			t.Fatalf("%d %s", code, body)
		}
		if tried, _ := b.seen(); tried != "acct-1" {
			t.Fatalf("with its credits known, tried %s", tried)
		}
	})
	t.Run("relayed", func(t *testing.T) {
		codexSignedIn(t)
		b := newResetBackend(t, "acct-1")
		heard := heardUsage(t, map[string]float64{"me@example.com": 100})
		srv := New()
		b.checkDirectLimit(t, srv, 1)
		b.mu.Lock()
		b.tried, b.credits["acct-1"] = nil, true
		b.mu.Unlock()
		heard.Store("me@example.com", true)
		provider.NoteCodexCredits("codex", "me@example.com", false) // what another test left
		provider.NoteCodexCredits("codex", "me@example.com", true)
		if tried, _ := b.seen(); tried != "" {
			t.Fatal("updated usage replayed request")
		}
		if code, body := resetPost(t, srv); code != 200 || !strings.Contains(body, "pong") {
			t.Fatalf("%d %s", code, body)
		}
	})
}

// The x-codex-credits-* headers and a codex.rate_limits event's credits
// are read as Codex reads them: both bools said, a spent balance none,
// the image allowance's headers not the account's.
func TestCodexCreditsRead(t *testing.T) {
	h := func(kv ...string) http.Header {
		out := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			out.Set(kv[i], kv[i+1])
		}
		return out
	}
	for _, c := range []struct {
		h      http.Header
		on, ok bool
	}{
		{h("x-codex-credits-has-credits", "true", "x-codex-credits-unlimited", "false", "x-codex-credits-balance", "28263.2358130000"), true, true},
		{h("x-codex-credits-has-credits", "True", "x-codex-credits-unlimited", "0"), true, true},
		{h("x-codex-credits-has-credits", "false", "x-codex-credits-unlimited", "1"), true, true},
		{h("x-codex-credits-has-credits", "false", "x-codex-credits-unlimited", "false"), false, true},
		{h("x-codex-credits-has-credits", "true", "x-codex-credits-unlimited", "false", "x-codex-credits-balance", "0"), false, true},
		{h("x-codex-credits-has-credits", "true"), false, false},
		{h("x-codex-credits-has-credits", "yes", "x-codex-credits-unlimited", "false"), false, false},
		{h("x-codex-active-limit", "imagegen_premium", "x-codex-credits-has-credits", "true", "x-codex-credits-unlimited", "false"), false, false},
	} {
		if on, ok := codexHeaderCredits(c.h); on != c.on || ok != c.ok {
			t.Errorf("%v: %v %v, want %v %v", c.h, on, ok, c.on, c.ok)
		}
	}
	for _, c := range []struct {
		data   string
		on, ok bool
	}{
		{`{"type":"codex.rate_limits","rate_limits":{},"credits":{"has_credits":true,"unlimited":false,"balance":"12.5"}}`, true, true},
		{`{"type":"codex.rate_limits","credits":{"has_credits":true,"unlimited":false,"balance":null}}`, true, true},
		{`{"type":"codex.rate_limits","credits":{"has_credits":false,"unlimited":false}}`, false, true},
		{`{"type":"codex.rate_limits","rate_limits":{}}`, false, false},
		{`{"type":"codex.rate_limits","metered_limit_name":"gpt-5.5-pro","credits":{"has_credits":true,"unlimited":false}}`, false, false},
		{`{"type":"response.created","credits":{"has_credits":true,"unlimited":false}}`, false, false},
	} {
		if on, ok := codexEventCredits([]byte(c.data)); on != c.on || ok != c.ok {
			t.Errorf("%s: %v %v, want %v %v", c.data, on, ok, c.on, c.ok)
		}
	}
}
