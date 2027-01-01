package gateway

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/provider/providertest"
)

// A ChatGPT account at 100% of its five hours that holds credits answers
// on them (the backend answers it): by default it is asked first as the
// order says and spends them; set not to spend its credits, it is held as
// used up and the next account takes the request, the trace saying why.
func TestCodexNoCreditsMovesOn(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	b := newResetBackend(t) // every account answers: the first on its credits
	capUsage(t, map[string]float64{"me@example.com": 100, "spare@example.com": 20})
	if err := provider.SetRouting("codex", provider.Ordered); err != nil {
		t.Fatal(err)
	}
	code, body := resetPost(t, New())
	if tried, _ := b.seen(); code != 200 || !strings.Contains(body, "pong") || tried != "acct-1" {
		t.Fatalf("credits spent: %d %s tried %s", code, body, tried)
	}

	if err := providertest.SetCodexCredits("Me@Example.com", false); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.tried = nil
	b.mu.Unlock()
	srv := New()
	code, body = resetPost(t, srv)
	if tried, _ := b.seen(); code != 200 || !strings.Contains(body, "pong") || tried != "acct-2" {
		t.Fatalf("credits not spent: %d %s tried %s", code, body, tried)
	}
	var left []string
	for _, r := range srv.Trace(t.Context(), 0, 0).Routes {
		for _, w := range r.Left {
			if w.NoCredits && w.Capped == 100 && w.CapBack != nil {
				left = append(left, w.Who)
			}
		}
	}
	if len(left) != 1 || left[0] != "me@example.com" {
		t.Fatalf("traced as held for its credits: %v", left)
	}
}

// Every account held, as none may spend its credits or one is at its cap:
// the client is refused as when all are used up (429), told why in the
// words of what holds each, and how to go on; nothing reaches the vendor.
func TestCodexNoCreditsEveryAccount(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	b := newResetBackend(t)
	capUsage(t, map[string]float64{"me@example.com": 100, "spare@example.com": 100})
	for _, u := range []string{"me@example.com", "spare@example.com"} {
		if err := providertest.SetCodexCredits(u, false); err != nil {
			t.Fatal(err)
		}
	}
	srv := New()
	code, body := resetPost(t, srv)
	if tried, _ := b.seen(); code != 429 || tried != "" {
		t.Fatalf("%d tried %q: %s", code, tried, body)
	}
	for _, want := range []string{"usage limit reached:", "set in MegaPie not to spend its credits", "me@example.com", "spare@example.com", "if an account holds credits, let it spend them", "quota credits"} {

		if !strings.Contains(body, want) {
			t.Errorf("no %q in %s", want, body)
		}
	}
	if strings.Contains(body, "usage cap reached") {
		t.Errorf("told as a cap: %s", body)
	}
	// the request's record says the same as the client was told
	if c := srv.Recent()[0]; c.Status != 429 || c.Error != "every account held: set not to spend its credits" {
		t.Errorf("recorded %d %q", c.Status, c.Error)
	}

	// one held at its cap, the other for its credits: both told
	if err := provider.SetAccountCap("codex", "me@example.com", 70); err != nil {
		t.Fatal(err)
	}
	code, body = resetPost(t, srv)
	if tried, _ := b.seen(); code != 429 || tried != "" {
		t.Fatalf("%d tried %q: %s", code, tried, body)
	}
	for _, want := range []string{"held by MegaPie", "past its 70% cap", "(spare@example.com) has used up a usage window and is set not to spend its credits", "account-cap", "if an account holds credits, let it spend them", "quota credits"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in %s", want, body)
		}
	}
	if c := srv.Recent()[0]; c.Status != 429 || c.Error != "every account held: at its usage cap or set not to spend its credits" {
		t.Errorf("recorded %d %q", c.Status, c.Error)
	}
}

func TestCodexNoCreditsDoesNotSpendAReset(t *testing.T) {
	codexSignedIn(t)
	b := newResetBackend(t)
	b.week["acct-1"], b.held["acct-1"] = 100, 1 // answers all the same: credits
	capUsage(t, map[string]float64{"me@example.com": 100})
	if err := providertest.SetCodexCredits("me@example.com", false); err != nil {
		t.Fatal(err)
	}
	srv := New()
	code, body := resetPost(t, srv)
	if tried, spent := b.seen(); code != 429 || !strings.Contains(body, "not to spend its credits") || tried != "" || spent != "" {
		t.Fatalf("no auto-reset: %d %s tried %q spent %q", code, body, tried, spent)
	}
	if err := provider.SetCodexAutoReset("me@example.com", true); err != nil {
		t.Fatal(err)
	}
	code, body = resetPost(t, srv)
	if tried, spent := b.seen(); code != 429 || !strings.Contains(body, "not to spend its credits") || tried != "" || spent != "" {
		t.Fatalf("auto-reset: %d %s tried %q spent %q", code, body, tried, spent)
	}
	if got := resetsTraced(srv); len(got) != 0 {
		t.Fatalf("traced %v", got)
	}
	routes := srv.Trace(t.Context(), 0, 0).Routes
	if len(routes) != 2 {
		t.Fatalf("want both refusals: %+v", routes)
	}
	for _, r := range routes {
		if r.Status != 429 || len(r.Tries) != 0 {
			t.Fatalf("blocked call reached upstream: %+v", r)
		}
	}
}

func TestCodexNoCreditsKeepsResetAfterRefusal(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	b := newResetBackend(t, "acct-1")
	b.held["acct-1"] = 0
	b.week["acct-2"], b.held["acct-2"] = 100, 1
	capUsage(t, map[string]float64{"me@example.com": 60, "spare@example.com": 100})
	if err := providertest.SetCodexCredits("spare@example.com", false); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetCodexAutoReset("spare@example.com", true); err != nil {
		t.Fatal(err)
	}
	srv := New()
	b.checkDirectLimit(t, srv, 1)
}

// creditsUsage is capUsage for Codex accounts whose five hours and week
// are each at used's share, those named in credits holding credits as
// /wham/usage says (provider.QuotaWindow.Credits).
func creditsUsage(t *testing.T, used map[string]float64, credits ...string) {
	t.Helper()
	old := allowances
	t.Cleanup(func() { allowances = old })
	allowances = func(string) map[string]provider.Allowance {
		out := map[string]provider.Allowance{}
		for u, n := range used {
			c := slices.Contains(credits, u)
			out[u] = provider.Allowance{
				{Used: n, Resets: time.Now().Add(2 * time.Hour), Span: 5 * time.Hour, Credits: c},
				{Used: n, Resets: time.Now().Add(3 * 24 * time.Hour), Span: 7 * 24 * time.Hour, Credits: c},
			}
		}
		return out
	}
}

// triesOf is each try of srv's routes, as account: why it failed, how
// long it rests and why, and whether it was asked again onto its credits.
func triesOf(srv *Server) []Try {
	var out []Try
	for _, r := range srv.Trace(context.Background(), 0, 0).Routes {
		out = append(out, r.Tries...)
	}
	return out
}

func TestCodexCreditsDoNotReplayAtTheEdge(t *testing.T) {
	t.Run("relayed", func(t *testing.T) {
		codexSignedIn(t)
		b := newResetBackend(t, "acct-1")
		b.credits["acct-1"], b.edge["acct-1"] = true, 1
		creditsUsage(t, map[string]float64{"me@example.com": 100}, "me@example.com")
		srv := New()
		b.checkDirectLimit(t, srv, 1)
		b.mu.Lock()
		b.edge["acct-1"] = 2
		b.mu.Unlock()
		b.checkDirectLimit(t, srv, 2)
	})
	t.Run("routed", func(t *testing.T) {
		codexSignedIn(t, "spare@example.com")
		b := newResetBackend(t, "acct-1", "acct-2")
		b.credits["acct-1"], b.edge["acct-1"] = true, 1
		creditsUsage(t, map[string]float64{"me@example.com": 100, "spare@example.com": 100}, "me@example.com")
		if err := provider.SetRouting("codex", provider.Ordered); err != nil {
			t.Fatal(err)
		}
		srv := New()
		b.checkDirectLimit(t, srv, 1)
	})
	t.Run("set not to spend them", func(t *testing.T) {
		codexSignedIn(t)
		b := newResetBackend(t, "acct-1")
		b.credits["acct-1"], b.edge["acct-1"] = true, 1
		creditsUsage(t, map[string]float64{"me@example.com": 100}, "me@example.com")
		if err := providertest.SetCodexCredits("me@example.com", false); err != nil {
			t.Fatal(err)
		}
		// held as used up (TestCodexNoCreditsEveryAccount): never sent,
		// so never asked again
		code, _ := resetPost(t, New())
		if tried, _ := b.seen(); code != 429 || tried != "" {
			t.Fatalf("%d tried %s", code, tried)
		}
	})
}

func TestCodexCreditsDoNotChangeRouteOnRefusal(t *testing.T) {
	t.Run("refused as out", func(t *testing.T) {
		codexSignedIn(t, "spare@example.com")
		b := newResetBackend(t, "acct-1")
		b.credits["acct-1"], b.edge["acct-1"] = true, 5
		creditsUsage(t, map[string]float64{"me@example.com": 100, "spare@example.com": 20}, "me@example.com")
		if err := provider.SetRouting("codex", provider.Ordered); err != nil {
			t.Fatal(err)
		}
		srv := New()
		b.checkDirectLimit(t, srv, 1)
	})
	t.Run("failed otherwise", func(t *testing.T) {
		codexSignedIn(t, "spare@example.com")
		b := newResetBackend(t)
		b.fails["acct-1"] = 500
		creditsUsage(t, map[string]float64{"me@example.com": 100, "spare@example.com": 20}, "me@example.com")
		if err := provider.SetRouting("codex", provider.Ordered); err != nil {
			t.Fatal(err)
		}
		srv := New()
		code, body := resetPost(t, srv)
		if tried, spent := b.seen(); code != 500 || !strings.Contains(body, "something went wrong") || tried != "acct-1" || spent != "" {
			t.Fatalf("%d %s tried %q spent %q", code, body, tried, spent)
		}
		if ts := triesOf(srv); len(ts) != 1 || ts[0].Credits || ts[0].Rest != nil || ts[0].Status != 500 {
			t.Fatalf("traced %+v", ts)
		}
	})
	t.Run("no credits", func(t *testing.T) {
		codexSignedIn(t, "spare@example.com")
		b := newResetBackend(t, "acct-1")
		creditsUsage(t, map[string]float64{"me@example.com": 100, "spare@example.com": 20})
		if err := provider.SetRouting("codex", provider.Ordered); err != nil {
			t.Fatal(err)
		}
		srv := New()
		b.checkDirectLimit(t, srv, 1)
	})
}

// Every account all but used up: one at 99% with no credits is asked
// before one at 100% that goes on on its credits, as what it has left
// of its allowance costs nothing more (#8141); the trace says the second
// holds them.
func TestCodexCreditsFirstOfTheSpent(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	b := newResetBackend(t)
	b.credits["acct-2"] = true
	creditsUsage(t, map[string]float64{"me@example.com": 99, "spare@example.com": 100}, "spare@example.com")
	srv := New()
	code, body := resetPost(t, srv)
	if tried, _ := b.seen(); code != 200 || !strings.Contains(body, "pong") || tried != "acct-1" {
		t.Fatalf("%d %s tried %s", code, body, tried)
	}
	rs := srv.Trace(t.Context(), 0, 0).Routes
	if len(rs) == 0 || len(rs[0].Order) != 2 || rs[0].Order[0].Who != "me@example.com" || rs[0].Order[0].Credits || !rs[0].Order[1].Credits {
		t.Fatalf("order %+v", rs)
	}
}

func TestCodexRefusalDoesNotMoveToPaidAccount(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	b := newResetBackend(t, "acct-1") // refused: its allowance is out
	b.credits["acct-2"] = true
	creditsUsage(t, map[string]float64{"me@example.com": 99, "spare@example.com": 100}, "spare@example.com")
	srv := New()
	b.checkDirectLimit(t, srv, 1)
	b.checkDirectLimit(t, srv, 2)
}
