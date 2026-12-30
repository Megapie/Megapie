package provider

import (
	"reflect"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/testenv"
)

func TestDailyCreditsInSystemZone(t *testing.T) {
	// 00:30 and 01:00 UTC on Dec 7: Dec 7 in Shanghai, Dec 6 in Los Angeles
	first := time.Date(2026, 12, 7, 0, 30, 0, 0, time.UTC)
	for _, c := range []struct{ set, day string }{
		{"Asia/Shanghai", "2026-12-07"},
		{"America/Los_Angeles", "2026-12-06"},
	} {
		t.Run(c.set, func(t *testing.T) {
			testenv.SetHome(t, t.TempDir())
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			loc, err := time.LoadLocation(c.set)
			if err != nil {
				t.Fatal(err)
			}
			testenv.Zone(t, loc)
			noteDailyCredits([]SubscriptionQuota{wbCard("workbuddy", "李雷", 100, 5600)}, first)
			noteDailyCredits([]SubscriptionQuota{wbCard("workbuddy", "李雷", 112.5, 5600)}, first.Add(30*time.Minute))
			got := withDailyCredits([]SubscriptionQuota{wbCard("workbuddy", "李雷", 112.5, 5600)}, first.Add(time.Hour))
			want := &DailyCredits{Since: c.day, Days: []DayCredits{{c.day, 12.5}}, Window: "Credits"}
			if d := dailyOf(t, got, "李雷"); !reflect.DeepEqual(d, want) {
				t.Errorf("days: %+v, want %+v", d, want)
			}
		})
	}
}
