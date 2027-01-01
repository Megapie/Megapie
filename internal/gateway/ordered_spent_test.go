package gateway

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// In order, an account at 98% of its week is still tried in its turn, and
// a failure that isn't the vendor saying it's out rests it as any failure,
// not until the week renews; Smart keeps it for when nothing else can take
// a request, as before. A week used up is out either way (#530).
func TestOrderedKeepsAnAccountAt98(t *testing.T) {
	forgetRouting()
	old := allowances
	defer func() { allowances = old }()
	now := time.Now()
	week := now.Add(39 * time.Hour)
	allowances = func(string) map[string]provider.Allowance {
		return map[string]provider.Allowance{
			"low@x.com":  {{Used: 98, Resets: week, Span: 7 * 24 * time.Hour}, {Used: 0, Resets: now.Add(5 * time.Hour), Span: 5 * time.Hour}},
			"full@x.com": {{Used: 100, Resets: week, Span: 7 * 24 * time.Hour}},
		}
	}
	acct := func(routing, user string) candidate {
		return candidate{p: provider.Provider{ID: "codex", Routing: routing, Account: &provider.Account{Agent: "codex", User: user}}, model: "gpt-5.6-sol", rest: "codex#" + routing + user}
	}
	if !ptrTo(acct(provider.Ordered, "low@x.com")).full(now).IsZero() {
		t.Fatal("in order, an account at 98% counts as full")
	}
	if !ptrTo(acct("", "low@x.com")).full(now).Equal(week) {
		t.Fatal("smart no longer counts an account at 98% as full")
	}
	if !ptrTo(acct(provider.Ordered, "full@x.com")).full(now).Equal(week) {
		t.Fatal("in order, a week used up isn't full")
	}

	for _, strategy := range []string{provider.Ordered, ""} {
		near := acct(strategy, "low@x.com")
		if until := near.quotaUntil(now); !until.IsZero() {
			t.Errorf("98%% used counted as exhausted until %v for %q", until, strategy)
		}
		full := acct(strategy, "full@x.com")
		if until := full.quotaUntil(now); !until.Equal(week) {
			t.Errorf("100%% used, quota until %v for %q, want %v", until, strategy, week)
		}
	}
}
