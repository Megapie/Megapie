package gateway

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A user on Discord: a ChatGPT account refused till its week's reset had
// the week reset early. Its usage, read at 95% before, was read at 0%, and
// the row went on saying "429 out of quota" till the old reset two days on.
// The refusal was for a week that has ended, so it ends with it. The same
// week read lower isn't one started again, and a refusal till another time
// stands (#2718).
func TestRestEndsWithTheWindowItNamed(t *testing.T) {
	far := time.Now().Add(50 * time.Hour).Truncate(time.Second)
	later := time.Now().Add(7 * 24 * time.Hour).Truncate(time.Second)
	for _, tc := range []struct {
		name  string
		until time.Time
		reset time.Time
		lifts bool
	}{
		{"its week reset early", far.Add(20 * time.Second), later, true},
		{"the same week", far, far, false},
		{"refused till another time", far.Add(3 * time.Hour), later, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			agent := fmt.Sprintf("plugin:moved-%d", easedRuns.Add(1))
			const user, model = "me@example.com", "gpt-6-luna"
			var mu sync.Mutex
			used, resets := 95.0, far
			provider.LoginUsageVia(func(_ context.Context, ag string) map[string]provider.SubscriptionQuota {
				if ag != agent {
					return map[string]provider.SubscriptionQuota{}
				}
				mu.Lock()
				defer mu.Unlock()
				r := resets
				return map[string]provider.SubscriptionQuota{user: {Provider: ag, Windows: []provider.QuotaWindow{
					{Name: "7 days", Used: used, Span: 7 * 24 * time.Hour, ResetsAt: &r},
				}}}
			})
			t.Cleanup(func() { provider.LoginUsageVia(nil) })
			readAs := func(u float64, at time.Time) {
				t.Helper()
				mu.Lock()
				used, resets = u, at
				mu.Unlock()
				provider.StaleAllowance(agent, user)
				waitFor(t, fmt.Sprintf("a reading of %v%%", u), func() bool {
					a := provider.Allowances(agent)[user]
					return len(a) > 0 && a[0].Used == u && a[0].Resets.Equal(at)
				})
			}
			readAs(95, far)
			c := candidate{p: provider.Provider{ID: "moved", Account: &provider.Account{Agent: agent, User: user}}, model: model, rest: "moved@" + user}
			id := c.restID()
			restingUntil.Lock()
			restingUntil.m[id], restingUntil.note[id] = tc.until, Rest{
				Why: failQuota, Status: http.StatusTooManyRequests, Until: tc.until, By: "resets", Key: id, Model: model,
				agent: agent, user: user,
			}
			restingUntil.Unlock()
			t.Cleanup(func() { clearRest(id) })
			readAs(0, tc.reset)
			resting := func() bool { _, ok := restOf(id); return ok }
			if tc.lifts {
				waitFor(t, "the rest till the old week's reset to end", func() bool { return !resting() })
				return
			}
			// the next reading is made only once this one's hooks were told
			readAs(1, tc.reset)
			if !resting() {
				t.Fatal("the rest ended, though no window it named has")
			}
		})
	}
}
