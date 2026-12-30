package provider

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestClaudeWarmRequiresConfirmedFiveHours(t *testing.T) {
	now := time.Now()
	five := QuotaWindow{Name: "5 hours", Span: 5 * time.Hour}
	week := QuotaWindow{Name: "7 days", Span: 7 * 24 * time.Hour}
	full := five
	full.Used = 100
	expired := five
	expired.NotReadSince = &now
	spentWeek := week
	spentWeek.Used = 100
	for _, tc := range []struct {
		name    string
		windows []QuotaWindow
		want    int
	}{
		{"unknown", nil, 0},
		{"week", []QuotaWindow{week}, 0},
		{"inferred", claudeWithUnstarted([]QuotaWindow{week}), 0},
		{"exhausted", []QuotaWindow{full, week}, 0},
		{"expired", []QuotaWindow{expired}, 0},
		{"week spent", []QuotaWindow{five, spentWeek}, 0},
		{"idle", []QuotaWindow{five, week}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := claudeWarmer(nil)
			c.path = filepath.Join(t.TempDir(), "warm.json")
			c.usage = func(context.Context) map[string]SubscriptionQuota {
				return map[string]SubscriptionQuota{"a": {Windows: tc.windows}}
			}
			calls := 0
			c.send = func(context.Context, string) error { calls++; return nil }
			c.pause = nil
			c.warmed = nil
			c.held = nil
			c.ownAt = nil
			c.warmNow(context.Background(), "all", nil)
			if calls != tc.want {
				t.Fatalf("sent %d requests, want %d", calls, tc.want)
			}
		})
	}
}

var claudeWindowsExpected = []QuotaWindow{{Name: "5 hours", Span: 5 * time.Hour}, {Name: "7 days", Span: 7 * 24 * time.Hour}}

func TestManualClaudeWarmSkipsUnknownAndDisabled(t *testing.T) {
	_, side := claudeAuthFixture(t, "")
	old := claudeWarmSend
	t.Cleanup(func() { claudeWarmSend = old })
	calls := 0
	WarmClaudeVia(func(context.Context, string) error { calls++; return nil })
	allowClaudeWarm(t, side.User)
	EnableClaudeWarmup(false)
	if err := WarmNow(context.Background(), "claude", side.User); err == nil || calls != 0 {
		t.Fatalf("disabled warm-up sent %d requests, error %v", calls, err)
	}
	EnableClaudeWarmup(true)
	LoginUsageVia(func(context.Context, string) map[string]SubscriptionQuota {
		return map[string]SubscriptionQuota{side.User: {Windows: claudeWithUnstarted(nil)}}
	})
	if err := WarmNow(context.Background(), "claude", side.User); err == nil || calls != 0 {
		t.Fatalf("unknown allowance sent %d requests, error %v", calls, err)
	}
}
