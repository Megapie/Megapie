package gateway

import (
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCodexResetWaitNeverSpendsOnRequest(t *testing.T) {
	const why = "reset for me@example.com not used: the week renews within the hours set to wait for it"
	for _, wait := range []int{72, 71, 0} {
		name := strconv.Itoa(wait) + "h"
		t.Run("signed in "+name, func(t *testing.T) {
			codexSignedIn(t)
			b := newResetBackend(t, "acct-1")
			if err := provider.SetCodexAutoResetCase("me@example.com", provider.ResetCaseWeek, true); err != nil {
				t.Fatal(err)
			}
			if err := provider.SetCodexResetWait(wait); err != nil {
				t.Fatal(err)
			}
			logs := keepLog(t)
			srv := New()
			code, body := resetPost(t, srv)
			tried, spent := b.seen()
			if code != 429 || !strings.Contains(body, "usage_limit_reached") || tried != "acct-1" || spent != "" {
				t.Fatalf("%d %s tried %s spent %s", code, body, tried, spent)
			}
			if got := resetsTraced(srv); len(got) != 0 {
				t.Fatalf("traced %v", got)
			}
			if n := strings.Count(logs.String(), why); n != 0 {
				t.Fatalf("logged %d times why, want 0:\n%s", n, logs.String())
			}
		})
		t.Run("routed "+name, func(t *testing.T) {
			codexSignedIn(t, "spare@example.com")
			b := newResetBackend(t, "acct-1", "acct-2")
			b.held["acct-2"] = 0
			if err := provider.SetCodexAutoResetCase("me@example.com", provider.ResetCaseWeek, true); err != nil {
				t.Fatal(err)
			}
			if err := provider.SetCodexResetWait(wait); err != nil {
				t.Fatal(err)
			}
			logs := keepLog(t)
			code, body := resetPost(t, New())
			tried, spent := b.seen()
			if code != 429 || tried != "acct-1" || spent != "" || !strings.Contains(body, "usage_limit_reached") {
				t.Fatalf("%d %s tried %q spent %q", code, body, tried, spent)
			}
			if strings.Contains(logs.String(), why) {
				t.Fatalf("unexpected reset decision:\n%s", logs.String())
			}
		})
		t.Run("before credits "+name, func(t *testing.T) {
			codexSignedIn(t)
			b := newResetBackend(t, "acct-1")
			b.credits["acct-1"] = true
			creditsUsage(t, map[string]float64{"me@example.com": 100}, "me@example.com")
			if err := provider.SetCodexAutoResetCase("me@example.com", provider.ResetCaseWeek, true); err != nil {
				t.Fatal(err)
			}
			if err := provider.SetCodexResetWait(wait); err != nil {
				t.Fatal(err)
			}
			logs := keepLog(t)
			code, body := resetPost(t, New())
			tried, spent := b.seen()
			if code != 200 || !strings.Contains(body, "pong") || tried != "acct-1" || spent != "" {
				t.Fatalf("%d %s tried %q spent %q", code, body, tried, spent)
			}
			if strings.Contains(logs.String(), why) {
				t.Fatalf("unexpected reset decision:\n%s", logs.String())
			}
		})
	}
}
