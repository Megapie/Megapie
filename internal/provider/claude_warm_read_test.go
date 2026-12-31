package provider

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// claudeWindowOver is an account in use and a saved one, both last read an
// hour ago with a 5-hour window that has started over since, and nobody using
// either: usage is what Claude Code's /usage answers from here on, runs the
// directories it ran in and warmed the ones a warm-up was sent to.
func claudeWindowOver(t *testing.T) (active, saved string, usage func(text string, err error), runs, warmed func() []string) {
	t.Helper()
	saved, _, _ = claudeOutSoon(t, "40")
	active = claudeActive(t)
	claudeUsedSince = func(time.Time) bool { return false }
	claudeAsked.Store(0)
	resetUsed(t)
	forgetUsageReadings()
	hour, over := time.Now().Add(-time.Hour), time.Now().Add(-time.Minute)
	week := time.Now().Add(72 * time.Hour)
	claudeUsage.Lock()
	claudeUsage.m = map[string]claudeUsageEntry{}
	for _, user := range []string{active, saved} {
		claudeUsage.m[strings.ToLower(user)] = claudeUsageEntry{at: hour, tried: hour, wait: claudeUsageWaitMax, whole: true, ws: []QuotaWindow{
			{Name: "5 hours", Span: 5 * time.Hour, Used: 40, ResetsAt: &over},
			{Name: "7 days", Span: 7 * 24 * time.Hour, Used: 17, ResetsAt: &week},
		}}
	}
	claudeUsage.Unlock()
	var mu sync.Mutex
	var text string
	var fail error
	var ran, sent []string
	UsageClaudeVia(func(_ context.Context, dir string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		ran = append(ran, dir)
		return text, fail
	})
	old := claudeWarmSend
	WarmClaudeVia(func(ctx context.Context, dir string) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, dir)
		renews := time.Now().Add(5 * time.Hour).Unix()
		ClaudeWarmTold(ctx, []ClaudeLimit{{Kind: "five_hour", Used: .01, ResetsAt: renews}}, map[string]int64{"five_hour": renews})
		return nil
	})
	EnableClaudeWarmup(true)
	t.Cleanup(func() { claudeWarmSend = old; EnableClaudeWarmup(false) })
	taken := func(from *[]string) func() []string {
		return func() []string {
			mu.Lock()
			defer mu.Unlock()
			out := *from
			*from = nil
			return out
		}
	}
	return active, saved, func(s string, err error) { mu.Lock(); text, fail = s, err; mu.Unlock() }, taken(&ran), taken(&sent)
}

func weekLine() string {
	return "Current week (all models): 17% used · resets " + time.Now().UTC().Add(72*time.Hour).Format("Jan 2 at 3pm") + " (UTC)\n"
}

// oneEach says dirs are one run for the account in use ("") and one in the
// saved account's own directory.
func oneEach(dirs []string) bool {
	return len(dirs) == 2 && (dirs[0] == "") != (dirs[1] == "")
}

func claudeWarmLook(t *testing.T) func() {
	t.Helper()
	w := claudeWarmer(claudeWarmSend)
	w.pause = nil
	return func() { w.timed(warmWait).warmNow(context.Background(), "all", nil) }
}

// A 5-hour window that starts over while nobody uses the account is what the
// warm-up is for: each account is asked what it has now, and started when
// Claude says its 5-hour allowance is there.
func TestClaudeWarmReadsAWindowThatStartedOver(t *testing.T) {
	_, _, usage, runs, warmed := claudeWindowOver(t)
	usage("Current session: 0% used\n"+weekLine(), nil)
	look := claudeWarmLook(t)
	look()
	if got := runs(); !oneEach(got) {
		t.Fatalf("/usage ran in %q, want once for each account", got)
	}
	if got := warmed(); !oneEach(got) {
		t.Fatalf("warm-ups went to %q, want one for each account", got)
	}
	look()
	if got := warmed(); len(got) != 0 {
		t.Fatalf("the windows run, and warm-ups went to %q", got)
	}
}

// Without that word from Claude nothing is sent, and an account isn't asked
// again at every look.
func TestClaudeWarmWaitsForClaudesWord(t *testing.T) {
	for name, tc := range map[string]struct {
		text string
		err  error
	}{
		"no 5-hour window told": {text: weekLine()},
		"the week is used up":   {text: "Current session: 0% used\n" + strings.Replace(weekLine(), "17%", "100%", 1)},
		"the read failed":       {err: errors.New("Claude Code: network is unreachable")},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, usage, runs, warmed := claudeWindowOver(t)
			usage(tc.text, tc.err)
			look := claudeWarmLook(t)
			for range 3 {
				look()
			}
			if got := warmed(); len(got) != 0 {
				t.Fatalf("warm-ups went to %q", got)
			}
			if got := runs(); !oneEach(got) {
				t.Fatalf("/usage ran in %q over three looks, want once for each account", got)
			}
		})
	}
}

// Warm up now is the user asking, so it reads the account it is pressed for
// even with Claude's allowance read only when asked.
func TestWarmNowReadsTheAccount(t *testing.T) {
	for _, reads := range []string{"", "asked"} {
		active, saved, usage, runs, warmed := claudeWindowOver(t)
		setClaudeReads(t, reads)
		t.Cleanup(func() { setClaudeReads(t, "") })
		usage("Current session: 0% used\n"+weekLine(), nil)
		for _, user := range []string{active, saved} {
			if err := WarmNow(context.Background(), "claude", user); err != nil {
				t.Fatalf("reads %q, %s: %v", reads, user, err)
			}
			if ran, sent := runs(), warmed(); len(ran) != 1 || len(sent) != 1 || (ran[0] == "") != (user == active) || (sent[0] == "") != (user == active) {
				t.Fatalf("reads %q, %s: /usage ran in %q, the warm-up in %q", reads, user, ran, sent)
			}
		}
	}
}
