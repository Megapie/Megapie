package provider

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	week      = 7 * 24 * time.Hour
	fiveHours = 5 * time.Hour
)

func win(name string, span time.Duration, used float64, resets time.Time) QuotaWindow {
	w := QuotaWindow{Name: name, Used: used, Span: span}
	if !resets.IsZero() {
		w.ResetsAt = &resets
	}
	return w
}

func TestWarmDue(t *testing.T) {
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	idleNow := win("7 days", week, 0, now.Add(week))
	running := win("7 days", week, 12, now.Add(3*24*time.Hour))
	for _, c := range []struct {
		name string
		p    warmWindow
		seen bool
		cur  QuotaWindow
		want bool
	}{
		{"first seen, unused", warmWindow{}, false, idleNow, true},
		{"first seen, reset not known", warmWindow{}, false, win("7 days", week, 0, time.Time{}), true},
		{"first seen, running", warmWindow{}, false, running, false},
		{"first seen, used a little", warmWindow{}, false, win("7 days", week, 0, now.Add(week-time.Hour)), false},
		{"the same window again", warmWindow{ResetsAt: *running.ResetsAt, Used: 12}, true, running, false},
		{"reset passed, unused since", warmWindow{ResetsAt: now.Add(-time.Minute), Used: 40}, true, idleNow, true},
		{"reset passed, used since", warmWindow{ResetsAt: now.Add(-time.Hour), Used: 0}, true, win("7 days", week, 3, now.Add(week-50*time.Minute)), false},
		{"reset early: use fell to nothing, reset kept", warmWindow{ResetsAt: now.Add(2 * 24 * time.Hour), Used: 70}, true,
			win("7 days", week, 0, now.Add(2*24*time.Hour)), true},
		{"reset early: no window running", warmWindow{ResetsAt: now.Add(2 * 24 * time.Hour), Used: 70}, true, idleNow, true},
		{"an unused window sliding on", warmWindow{ResetsAt: now.Add(week - 5*time.Minute)}, true, idleNow, false},
		{"reset early, nothing used before", warmWindow{ResetsAt: now.Add(5 * 24 * time.Hour)}, true, idleNow, true},
		{"reset early, nothing used before, left out", warmWindow{ResetsAt: now.Add(5 * 24 * time.Hour)}, true, win("7 days", week, 0, time.Time{}), true},
		{"running, nothing used yet", warmWindow{ResetsAt: now.Add(5 * 24 * time.Hour)}, true, win("7 days", week, 0, now.Add(5*24*time.Hour)), false},
		{"a stale read past its reset", warmWindow{ResetsAt: now.Add(-time.Minute), Used: 50}, true,
			win("7 days", week, 50, now.Add(-time.Minute)), true},
		{"a failed warm-up", warmWindow{Pending: true, Failed: 1}, true, running, true},
		{"still not started, its retry come", warmWindow{Idle: 1, Retry: now}, true, win("7 days", week, 0, time.Time{}), true},
		{"still not started, before its retry", warmWindow{Idle: 1, Retry: now.Add(time.Minute)}, true, win("7 days", week, 0, time.Time{}), false},
		{"not started before, running now", warmWindow{Idle: 1}, true, running, false},
	} {
		if got := warmDue(c.p, c.seen, asOf(c.cur, now), now); got != c.want {
			t.Errorf("%s: due %v, want %v", c.name, got, c.want)
		}
	}
}

// fakeWarm is an account's windows as the backend tells them, and the
// warm-ups sent.
type fakeWarm struct {
	now  time.Time
	ws   map[string][]QuotaWindow
	errs map[string]error
	sent []string
}

func (f *fakeWarm) warmer(path string) windowWarmer {
	return windowWarmer{path: path, now: func() time.Time { return f.now },
		usage: func(context.Context) map[string]SubscriptionQuota {
			out := map[string]SubscriptionQuota{}
			for u, ws := range f.ws {
				out[u] = SubscriptionQuota{Provider: "codex", User: u, Windows: ws}
			}
			return out
		},
		send: func(_ context.Context, user string) error {
			f.sent = append(f.sent, user)
			return f.errs[user]
		}}
}

func (f *fakeWarm) run(t *testing.T, path, which string) []warmResult {
	t.Helper()
	return f.warmer(path).warmNow(context.Background(), which, nil)
}

func TestWarmWindowOncePerReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claude-warmup.json")
	start := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	f := &fakeWarm{now: start, errs: map[string]error{}}
	resets := start.Add(10 * time.Minute)
	f.ws = map[string][]QuotaWindow{
		"a@example.com": {win("5 hours", fiveHours, 30, start.Add(time.Hour)), win("7 days", week, 60, resets)},
		"b@example.com": {win("7 days", week, 10, start.Add(3*24*time.Hour))},
	}
	// running windows are only noted
	if rs := f.run(t, path, "week"); len(rs) != 0 || len(f.sent) != 0 {
		t.Fatalf("warmed running windows: %+v", rs)
	}
	// a's week resets; the next read, cached from before, still has the
	// old window: it has started over all the same
	f.now = resets.Add(time.Minute)
	rs := f.run(t, path, "week")
	if len(rs) != 1 || rs[0].User != "a@example.com" || strings.Join(rs[0].Windows, ",") != "7 days" || rs[0].Err != "" {
		t.Fatalf("after the reset: %+v", rs)
	}
	// once: the read now shows it unused, then the window it started
	f.ws["a@example.com"][1] = win("7 days", week, 0, f.now.Add(week))
	f.now = f.now.Add(5 * time.Minute)
	f.run(t, path, "week")
	f.ws["a@example.com"][1] = win("7 days", week, 0, resets.Add(time.Minute+week))
	f.now = f.now.Add(5 * time.Minute)
	f.run(t, path, "week")
	// nor after a restart, which reads what was kept
	f.now = f.now.Add(5 * time.Minute)
	f.run(t, path, "week")
	if strings.Join(f.sent, ",") != "a@example.com" {
		t.Fatalf("sent %v", f.sent)
	}
	if w := warmedIn(path)["a@example.com"]; !w.Equal(resets.Add(time.Minute)) {
		t.Fatalf("warmed at %v", w)
	}

	// OpenAI resets b early: its use falls to nothing before its reset
	f.ws["b@example.com"][0].Used = 0
	f.now = f.now.Add(5 * time.Minute)
	bWarmed := f.now
	if rs := f.run(t, path, "week"); len(rs) != 1 || rs[0].User != "b@example.com" {
		t.Fatalf("early reset: %+v", rs)
	}
	f.now = f.now.Add(5 * time.Minute)
	f.run(t, path, "week")
	if strings.Join(f.sent, ",") != "a@example.com,b@example.com" {
		t.Fatalf("sent %v", f.sent)
	}

	// the 5-hour window only when asked for, and both windows one request
	f.sent = nil
	f.ws["a@example.com"][0] = win("5 hours", fiveHours, 0, time.Time{})
	f.now = f.now.Add(5 * time.Minute)
	if rs := f.run(t, path, "week"); len(rs) != 0 {
		t.Fatalf("the 5-hour window, weekly only: %+v", rs)
	}
	// both weeks running from their warm-ups, nothing used: each reset a
	// week from its warm-up, as the backend reports a started window
	f.ws["a@example.com"][1] = win("7 days", week, 0, resets.Add(time.Minute+week))
	f.ws["b@example.com"][0] = win("7 days", week, 0, bWarmed.Add(week))
	var hours []string
	for _, r := range f.run(t, path, "all") {
		hours = append(hours, r.User+":"+strings.Join(r.Windows, "+"))
	}
	// a's week is running (warmed above, its reset a week off): only its 5 hours
	if strings.Join(hours, ",") != "a@example.com:5 hours" {
		t.Fatalf("all: %v", hours)
	}
}

// shangyuan0818 (10-24): a reset card spent on a weekly window, the
// warm-up after it, nothing used since, then OpenAI resets everyone's
// limits. The window had no use to fall from and its old reset hadn't
// come, so the official reset went without a warm-up.
func TestWarmAfterResetCardThenOfficialReset(t *testing.T) {
	for _, c := range []struct {
		name   string
		which  string
		window string
		span   time.Duration
		expect []QuotaWindow
		// left out: the backend leaves a window not started out of its read
		// (Anthropic), rather than reporting its reset a whole span away
		leftOut bool
	}{
		{"codex week", "week", "7 days", week, nil, false},
		{"codex 5 hours", "all", "5 hours", fiveHours, nil, false},
		{"claude week, left out", "week", "7 days", week, claudeWindowsExpected, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "claude-warmup.json")
			start := time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)
			f := &fakeWarm{now: start, errs: map[string]error{}}
			idleAt := func(now time.Time) QuotaWindow {
				if c.leftOut {
					return QuotaWindow{}
				}
				return win(c.window, c.span, 0, now.Add(c.span))
			}
			set := func(w QuotaWindow) {
				if w.Span == 0 {
					f.ws["a@example.com"] = nil
				} else {
					f.ws["a@example.com"] = []QuotaWindow{w}
				}
			}
			f.ws = map[string][]QuotaWindow{
				"a@example.com": {win(c.window, c.span, 55, start.Add(c.span/2))},
				// another account, running all along: never sent one
				"b@example.com": {win(c.window, c.span, 20, start.Add(c.span*9/10))},
			}
			w := f.warmer(path)
			w.expect = c.expect
			run := func() { w.warmNow(context.Background(), c.which, nil) }
			run()
			// a reset card is spent: the window starts over, at nothing used
			f.now = start.Add(5 * time.Minute)
			set(idleAt(f.now))
			run()
			if strings.Join(f.sent, ",") != "a@example.com" {
				t.Fatalf("after the reset card, sent %v", f.sent)
			}
			// the warm-up started it; nothing is used after
			warmed := f.now
			set(win(c.window, c.span, 0, warmed.Add(c.span)))
			for f.now.Before(warmed.Add(c.span / 3)) {
				f.now = f.now.Add(warmEvery)
				run()
			}
			if len(f.sent) != 1 {
				t.Fatalf("a running window sent again: %v", f.sent)
			}
			// OpenAI resets everyone's limits: not started again
			official := f.now
			f.now = official.Add(warmEvery)
			set(idleAt(f.now))
			run()
			if strings.Join(f.sent, ",") != "a@example.com,a@example.com" {
				t.Fatalf("after the official reset, sent %v", f.sent)
			}
			// that one started it: once
			set(win(c.window, c.span, 0, f.now.Add(c.span)))
			for range 12 {
				f.now = f.now.Add(warmEvery)
				run()
			}
			if len(f.sent) != 2 {
				t.Fatalf("sent again after the window started: %v", f.sent)
			}
		})
	}
}

func TestWarmWindowFailureRetried(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claude-warmup.json")
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	f := &fakeWarm{now: now, errs: map[string]error{"a@example.com": errors.New("503")},
		ws: map[string][]QuotaWindow{"a@example.com": {win("7 days", week, 0, now.Add(week))}}}
	for i := range warmTries + 2 {
		f.now = now.Add(time.Duration(i) * 5 * time.Minute)
		f.ws["a@example.com"][0] = win("7 days", week, 0, f.now.Add(week))
		f.run(t, path, "week")
	}
	if len(f.sent) != warmTries {
		t.Fatalf("tried %d times, want %d", len(f.sent), warmTries)
	}
	if w := warmedIn(path); !w["a@example.com"].IsZero() {
		t.Fatalf("warmed: %v", w)
	}
}

// Codex can report an unused window with a reset a full span away. If a
// successful request leaves that window untouched, it still needs a retry.
func TestUnusedFiveHourWindowRetried(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claude-warmup.json")
	start := time.Date(2026, 9, 29, 6, 0, 0, 0, time.UTC)
	f := &fakeWarm{now: start, errs: map[string]error{}}
	f.ws = map[string][]QuotaWindow{"a@example.com": {{Name: "5 hours", Span: fiveHours, ResetSecs: int64(fiveHours.Seconds())}}}
	for i := range 10 {
		f.now = start.Add(time.Duration(i) * 5 * time.Minute)
		// The backend keeps reporting an unstarted window, rather than a
		// countdown from the first warm-up.
		f.run(t, path, "all")
	}
	if len(f.sent) != 3 {
		t.Fatalf("sent %d times in 45 minutes, want initial, 15-minute and 45-minute retries", len(f.sent))
	}
	// Once its reset counts down from the first request, stop retrying.
	f.now = start.Add(50 * time.Minute)
	reset := start.Add(45*time.Minute + fiveHours)
	f.ws["a@example.com"][0] = win("5 hours", fiveHours, 0, reset)
	f.run(t, path, "all")
	f.now = start.Add(2 * time.Hour)
	f.run(t, path, "all")
	f.now = start.Add(2*time.Hour + 5*time.Minute)
	f.ws["a@example.com"][0] = win("5 hours", fiveHours, 2, reset)
	f.run(t, path, "all")
	if len(f.sent) != 3 {
		t.Fatalf("retried a running window: %v", f.sent)
	}
	f.now = reset.Add(time.Minute)
	f.run(t, path, "all")
	if len(f.sent) != 4 {
		t.Fatalf("did not warm the next reset: %v", f.sent)
	}
}
