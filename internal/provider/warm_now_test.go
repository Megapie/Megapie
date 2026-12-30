package provider

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWarmNowRejectsOtherPlans(t *testing.T) {
	EnableClaudeWarmup(true)
	t.Cleanup(func() { EnableClaudeWarmup(false) })
	for _, agent := range []string{"codex", "grok", "copilot"} {
		if err := WarmNow(context.Background(), agent, "me@example.com"); err == nil {
			t.Fatalf("%s accepted a warm-up", agent)
		}
		if _, err := WarmAll(context.Background(), agent); err == nil {
			t.Fatalf("%s accepted a batch warm-up", agent)
		}
	}
}

func allowClaudeWarm(t *testing.T, users ...string) {
	t.Helper()
	EnableClaudeWarmup(true)
	LoginUsageVia(func(context.Context, string) map[string]SubscriptionQuota {
		q := map[string]SubscriptionQuota{}
		for _, user := range users {
			q[user] = SubscriptionQuota{Windows: []QuotaWindow{{Name: "5 hours", Span: 5 * time.Hour}}}
		}
		return q
	})
	t.Cleanup(func() { EnableClaudeWarmup(false); LoginUsageVia(nil) })
}

// A Claude account's Warm up now is Claude Code's run the scheduled
// warm-up makes (WarmClaudeVia), in that account's own config directory.
func TestWarmNowClaudeRunsClaudeCode(t *testing.T) {
	_, side := claudeAuthFixture(t, "")
	allowClaudeWarm(t, side.User, "own@example.com")
	rememberLogins(true) // the one Claude Code is signed in to, listed beside it
	old := claudeWarmSend
	t.Cleanup(func() { claudeWarmSend = old })
	claudeWarmSend = nil
	if err := WarmNow(context.Background(), "claude", side.User); err == nil {
		t.Fatal("warmed with no Claude Code to send it")
	}
	var mu sync.Mutex
	var dirs []string
	fail := error(nil)
	WarmClaudeVia(func(_ context.Context, dir string) error {
		mu.Lock()
		defer mu.Unlock()
		dirs = append(dirs, dir)
		return fail
	})
	if err := WarmNow(context.Background(), "claude", side.User); err != nil {
		t.Fatalf("saved account: %v", err)
	}
	if err := WarmNow(context.Background(), "claude", "own@example.com"); err != nil {
		t.Fatalf("own account: %v", err)
	}
	if len(dirs) != 2 || dirs[0] == "" || dirs[1] != "" {
		t.Fatalf("Claude Code run in %q, want the saved account's directory, then its own", dirs)
	}
	fail = errors.New("Claude Code: You've hit your session limit")
	if err := WarmNow(context.Background(), "claude", "own@example.com"); err == nil || !strings.Contains(err.Error(), "session limit") {
		t.Fatalf("failed run: %v", err)
	}
}

// An account whose sign-in lapsed is sent nothing, and says so.
func TestWarmNowLapsedAccount(t *testing.T) {
	_, side := claudeAuthFixture(t, "Failed to authenticate: OAuth token revoked")
	allowClaudeWarm(t, side.User)
	old := claudeWarmSend
	t.Cleanup(func() { claudeWarmSend = old })
	ran := 0
	WarmClaudeVia(func(context.Context, string) error { ran++; return nil })
	err := WarmNow(context.Background(), "claude", side.User)
	if err == nil || !strings.Contains(err.Error(), "signing in again") || ran != 0 {
		t.Fatalf("lapsed: %v, %d runs", err, ran)
	}
}
