package gateway

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// Codex signed in to its one ChatGPT account, which the user holds to a
// limit: Codex's own turns and drawings keep to it, as another agent's on
// codex/gpt-5.5 do. Relayed as they came, only a turn was held, and only at
// the account's usage cap.
func TestCodexOneAccountKeepsToItsLimits(t *testing.T) {
	const me = "me@example.com"
	turn := [2]string{CodexPath + "/responses", `{"model":"gpt-5.5","stream":true,"input":%q}`}
	drawing := [2]string{CodexPath + "/images/generations", `{"model":"gpt-image-2","prompt":%q}`}
	for _, c := range []struct {
		name       string
		limit      func() error
		calls      [][2]string
		sent, told []string
	}{
		{"one at once", func() error { return provider.SetAccountConcurrency("codex", me, new(1)) }, [][2]string{turn, drawing},
			[]string{"r1 acct-1 0s", "r2 acct-1 10s", "r3 acct-1 20s"},
			[]string{"r1 answered", "r2 answered", "r3 answered"}},
		{"two a minute", func() error { return provider.SetRPM("codex", 2) }, [][2]string{turn, drawing},
			[]string{"r1 acct-1 0s", "r2 acct-1 1s", "r3 acct-1 1m1s"},
			[]string{"r1 answered", "r2 answered", "r3 answered"}},
		{"one conversation", func() error { return provider.SetSessions("codex", 1) }, [][2]string{turn},
			[]string{"r1 acct-1 0s"},
			[]string{"r2 429 at 1s: ", "r3 429 at 2s: ", "r1 answered"}},
		{"its usage cap", func() error { return provider.SetAccountCap("codex", me, 50) }, [][2]string{turn, drawing},
			nil,
			[]string{"r1 429 at 0s: ", "r2 429 at 1s: ", "r3 429 at 2s: "}},
	} {
		for _, call := range c.calls {
			t.Run(c.name+strings.TrimPrefix(call[0], CodexPath), func(t *testing.T) {
				codexSignedIn(t)
				if err := c.limit(); err != nil {
					t.Fatal(err)
				}
				nearAt(t, map[string]float64{me: 60})
				synctest.Test(t, func(t *testing.T) {
					v := &lineVendor{takes: map[string]time.Duration{"r1": 10 * time.Second, "r2": 10 * time.Second, "r3": 10 * time.Second}}
					told := lineUp(New(), v, call[0], call[1], everySecond(3)...)
					if !slices.Equal(v.sent, c.sent) {
						t.Errorf("ChatGPT saw %q", v.sent)
					}
					if !slices.EqualFunc(told, c.told, strings.HasPrefix) {
						t.Errorf("Codex was told %q", told)
					}
				})
			})
		}
	}
}
