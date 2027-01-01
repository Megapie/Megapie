package gateway

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func TestPluginCreditsLiftTheWindowRest(t *testing.T) {
	fresh(t)
	until := time.Now().Add(20 * 24 * time.Hour)
	exhaust := func(id, agent, user string) string {
		c := candidate{p: provider.Provider{ID: id, Account: &provider.Account{Agent: agent, User: user}}}
		key := c.rememberQuota(until).Key
		t.Cleanup(func() { clearRest(key) })
		return key
	}
	resting := func(key string) bool {
		r, ok := restOf(key)
		return ok && r.Until.Equal(until)
	}
	bonus := exhaust("kiro", "plugin:kiro", "Bonus@Example.com")
	other := exhaust("kiro", "plugin:kiro", "other@example.com")
	zed := exhaust("zed", "plugin:zed", "bonus@example.com")
	const rate = "kiro#rate"
	restingUntil.Lock()
	restingUntil.m[rate], restingUntil.note[rate] = until, Rest{Why: failRate, Status: 429, By: "backoff", agent: "plugin:kiro", user: "bonus@example.com"}
	restingUntil.Unlock()
	t.Cleanup(func() { clearRest(rate) })
	if !resting(bonus) {
		t.Fatal("account was not marked exhausted")
	}

	creditsKnown("plugin:kiro", "bonus@example.com")

	if resting(bonus) {
		t.Error("the account's window rest stands though it goes on on its bonus credits")
	}
	for _, k := range []string{rate, other, zed} {
		if !resting(k) {
			t.Errorf("%s was lifted: only the account found on credits, out of its window, is", k)
		}
	}

	// an agent that is neither Codex nor a plugin's is not lifted
	claude := exhaust("x", "claude", "bonus@example.com")
	creditsKnown("claude", "bonus@example.com")
	if !resting(claude) {
		t.Error("a Claude account's rest was lifted by credits it can't hold")
	}
}
