package gateway

import (
	"net/http"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// Claude Code signed in to a, with b on beside it; then signed in to b
// (magpie switching it, or the user). The account the agent is on is
// named by the provider's id alone, so the switch hands "claude" from a to
// b — but a conversation a answered stays with a, and
// the allowance belongs to the account (#209).
func TestLoginSwitchKeepsEachAccountItself(t *testing.T) {
	acct := func(user, rest string) candidate {
		return candidate{p: provider.Provider{ID: "claude",
			Account: &provider.Account{Agent: "claude", User: user}}, model: "claude-opus-4-8", rest: rest}
	}
	fresh(t)
	a, b := acct("a@example.com", "claude"), acct("b@example.com", "claude@b@example.com")
	h := http.Header{}
	h.Set("x-claude-code-session-id", "login-switch-209")
	body := []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	pl := planned{order: make([]Weighed, 2)}
	_, _, _, key := affine("t", provider.AffinitySession, false, false, false, h, provider.Anthropic, body, body, []candidate{a, b}, pl)
	answered(key, &a, 1, Usage{})
	servedCandidate(&a)

	// signed in to b now
	a2, b2 := acct("a@example.com", "claude@a@example.com"), acct("b@example.com", "claude")
	cs, _, aff, _ := affine("t", provider.AffinitySession, false, false, false, h, provider.Anthropic, body, body, []candidate{b2, a2}, planned{order: make([]Weighed, 2)})
	if cs[0].p.Account.User != "a@example.com" || !aff.Kept {
		t.Fatalf("the conversation went to %s (kept %v, %s)", cs[0].p.Account.User, aff.Kept, aff.Why)
	}
	if a.restKey() != a2.restKey() || b.restKey() != b2.restKey() || a2.restKey() == b2.restKey() {
		t.Fatal("account identities changed when the active login switched")
	}
	until := time.Now().Add(time.Hour)
	a2.rememberQuota(until)
	b2.rememberQuota(until)
	servedCandidate(&b2)
	if r, ok := restOf(a.restKey()); !ok || !r.Until.Equal(until) {
		t.Fatal("cleared the other account's quota")
	}
	if _, ok := restOf(b.restKey()); ok {
		t.Fatal("kept the answered account's quota")
	}

}
