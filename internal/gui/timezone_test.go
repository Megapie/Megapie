package gui

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
	"github.com/yetone/magpie/internal/usage"
)

func TestTrayTimesInSystemZone(t *testing.T) {
	la, err1 := time.LoadLocation("America/Los_Angeles")
	sh, err2 := time.LoadLocation("Asia/Shanghai")
	if err1 != nil || err2 != nil {
		t.Skip(err1, err2)
	}
	appearanceHome(t)
	read := time.Date(2026, 9, 27, 1, 5, 0, 0, time.UTC)        // Sep 27 09:05 in Shanghai, Sep 26 18:05 in LA
	now := time.Date(2026, 9, 28, 15, 0, 0, 0, time.UTC)        // 23:00 in Shanghai, 08:00 in LA
	reset := time.Date(2026, 9, 28, 17, 30, 0, 0, time.UTC)     // 01:30 tomorrow in Shanghai, 10:30 today in LA
	midnight := time.Date(2026, 9, 28, 15, 59, 30, 0, time.UTC) // 30s before Shanghai's midnight
	asOf := func() string { return trayAsOf("en", provider.SubscriptionQuota{AsOf: &read}) }
	summed := func() int {
		var n int
		old := trayQuerySum
		trayQuerySum = func(usage.Period) usage.Totals { n++; return usage.Totals{} }
		defer func() { trayQuerySum = old }()
		var m trayTotalMemo
		m.sum(usage.Today, midnight)
		m.sum(usage.Today, midnight.Add(40*time.Second))
		return n
	}

	testenv.Zone(t, sh)
	if got := asOf(); got != "\nas of Sep 27 09:05, couldn't be read just now" {
		t.Errorf("Shanghai: as of %q", got)
	}
	if got, want := provider.ResetClock(reset, now), "tomorrow 01:30"; got != want {
		t.Errorf("Shanghai: resets %q, want %q", got, want)
	}
	if n := summed(); n != 2 {
		t.Errorf("Shanghai: Today summed %d times across its midnight, want 2", n)
	}

	testenv.Zone(t, la)
	if got := asOf(); got != "\nas of Sep 26 18:05, couldn't be read just now" {
		t.Errorf("system: as of %q", got)
	}
	if got, want := provider.ResetClock(reset, now), "10:30"; got != want {
		t.Errorf("system: resets %q, want %q", got, want)
	}
	if n := summed(); n != 1 {
		t.Errorf("system: Today summed %d times within LA's day, want 1", n)
	}
}

func TestPluginPageDayInBrowserZone(t *testing.T) {
	on, _ := dayPlugin(t)
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skip(err)
	}
	testenv.Zone(t, sh)
	// 01:00 UTC on Dec 7: 09:00 on Dec 7 in Shanghai, 17:00 on Dec 6 in
	// Los Angeles
	call := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	held := usage.Clock
	usage.Clock = func() time.Time { return call.Add(time.Hour).In(time.Local) }
	t.Cleanup(func() { usage.Clock = held })
	usage.Append(usage.Record{Time: call, Agent: "claude", Provider: "relay", Model: "m", Input: 10, Status: 200})
	h := pageMux()
	w := pagePost(h, "/api/plugin-pages/read", map[string]any{"spec": on, "read": "usage:day", "params": map[string]any{"tz": "America/Los_Angeles"}})
	var day struct {
		Date, Today, Zone string
		Calls             int
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &day) != nil {
		t.Fatalf("usage:day: %d %s", w.Code, w.Body)
	}
	if day.Date != "2026-12-06" || day.Today != day.Date || day.Calls != 1 || day.Zone != "" {
		t.Fatalf("wrong day in browser zone: %+v", day)
	}
}
