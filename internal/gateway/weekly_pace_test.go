package gateway

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func TestUnknownCodexAccountIsAsked(t *testing.T) {
	old := allowances
	defer func() { allowances = old }()
	freshAnswered(t)
	now := time.Now()
	share := map[string]provider.Allowance{}
	allowances = func(string) map[string]provider.Allowance { return share }
	var cs []candidate
	for i := range 11 {
		user := fmt.Sprintf("u%02d@x.com", i)
		cs = append(cs, candidate{p: provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: user}}, model: "gpt-5.6-sol", rest: "codex#" + user})
		if i == 7 {
			continue // its reading never came back
		}
		share[user] = provider.Allowance{
			{Used: 5, Resets: now.Add(3 * time.Hour), Span: 5 * time.Hour},
			{Used: float64(10 + 5*i), Resets: now.Add(time.Duration(30+10*i) * time.Hour), Span: 7 * 24 * time.Hour},
		}
	}
	{
		p := provider.Provider{ID: "codex"}
		got, _ := weigh(p, slices.Clone(cs), "gpt-5.6-sol", provider.Chat)
		if u := got[0].p.Account.User; u != "u07@x.com" {
			t.Fatalf("%s first, the account not known is never asked", u)
		}
	}
	noteCodexAnswered("codex", "u07@x.com", now)
	{
		p := provider.Provider{ID: "codex"}
		got, _ := weigh(p, slices.Clone(cs), "gpt-5.6-sol", provider.Chat)
		if u := got[0].p.Account.User; u == "u07@x.com" {
			t.Fatalf("answered a moment ago and still first")
		}
	}
	noteCodexAnswered("codex", "u07@x.com", now.Add(-codexLearnAgain-time.Minute))
	p := provider.Provider{ID: "codex"}
	if got, _ := weigh(p, slices.Clone(cs), "gpt-5.6-sol", provider.Chat); got[0].p.Account.User != "u07@x.com" {
		t.Fatalf("an hour on, not known still, it isn't asked again: %s", got[0].p.Account.User)
	}
	// none known (every reading held, or not back yet): the order stands,
	// no week started before it is needed
	for k := range share {
		delete(share, k)
	}
	noteCodexAnswered("codex", "u00@x.com", now) // not to be asked behind the rest
	{
		p := provider.Provider{ID: "codex"}
		got, _ := weigh(p, slices.Clone(cs), "gpt-5.6-sol", provider.Chat)
		if u := got[0].p.Account.User; u != "u00@x.com" {
			t.Fatalf("none known: %s first, not the first listed", u)
		}
	}
}

// freshAnswered has no Codex account answered lately, until t ends.
func freshAnswered(t *testing.T) {
	t.Helper()
	codexAnswered.Lock()
	was := codexAnswered.m
	codexAnswered.m = map[string]time.Time{}
	codexAnswered.Unlock()
	t.Cleanup(func() {
		codexAnswered.Lock()
		codexAnswered.m = was
		codexAnswered.Unlock()
	})
}
