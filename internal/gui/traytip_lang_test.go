package gui

import (
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// yi_time on Discord: magpie set to Chinese on Windows, and the tray icon's
// tooltip said "Today: 121K tokens (2.9K in · 180 out · 118K cached)" and
// "3 requests" in English. The tooltip is in magpie's language, as the
// tray menu is: the idle tip, magpie's totals and a subscription's
// windows. A window's name and the numbers are the card's own.
func TestTrayTooltipFollowsMagpiesLanguage(t *testing.T) {
	// yi_time's numbers
	today := usage.Totals{Calls: 3, Input: 2_900, Output: 180, CacheRead: 118_000}
	if got, want := trayIdleTip("zh", today, "usd", 0), "MegaPie\n今天：121K token（输入 2.9K · 输出 180 · 缓存 118K）\n3 个请求"; got != want {
		t.Errorf("zh idle tip =\n%q, want\n%q", got, want)
	}
	if got, want := trayIdleTip("en", today, "usd", 0), "MegaPie\nToday: 121K tokens (2.9K in · 180 out · 118K cached)\n3 requests"; got != want {
		t.Errorf("en idle tip =\n%q, want\n%q", got, want)
	}
	if got, want := trayTotalCard("zh", "usage:today", today, "usd", 0).Name, "MegaPie 今日\n121K token（输入 2.9K · 输出 180 · 缓存 118K）\n3 个请求"; got != want {
		t.Errorf("zh total card =\n%q, want\n%q", got, want)
	}

	now := time.Now()
	asOf := now.Add(-time.Hour)
	card := provider.SubscriptionQuota{Provider: "claude", Name: "Claude", AsOf: &asOf,
		Windows: []provider.QuotaWindow{{Name: "5h", Used: 42, ResetSecs: 3*3600 + 10*60}}}
	_, tip := trayCardText("zh", card, now, nil)
	for _, w := range []string{"Claude\n", "5h 已用 42%", "3 小时 10 分 后重置", "截至 ", "暂时无法获取最新额度"} {
		if !strings.Contains(tip, w) {
			t.Errorf("zh card tooltip %q lacks %q", tip, w)
		}
	}

	english := []string{"Today", "tokens", "K in", "0 in", " out", "cached", "request", " used", " left", "resets", "as of", "Last 7", "no known price", "couldn't", "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	priced := today
	priced.Cost, priced.Unpriced = 1.5, 1
	readAt := now.Add(-2 * time.Hour)
	windows := card
	windows.ReadAt = &readAt
	windows.Windows = []provider.QuotaWindow{{Name: "5 hours", Used: 42.5, ResetSecs: 3*3600 + 10*60}, {Name: "7 days", Used: 3, ResetSecs: 4*86400 + 3600}, {Name: "x", Used: 1, ResetSecs: 120}}
	tips := []string{
		trayIdleTip("zh", priced, "usd", 0),
		trayIdleTip("zh", usage.Totals{Calls: 1, Input: 5}, "usd", 0),
		trayIdleTip("zh", usage.Totals{}, "usd", 0),
		trayTotalCard("zh", "usage:today", priced, "usd", 0).Name,
		trayTotalCard("zh", "usage:7d", priced, "usd", 0).Name,
	}
	_, tip = trayCardText("zh", windows, now, nil)
	tips = append(tips, tip)
	_, _, view := TrayCardsView("zh", []provider.SubscriptionQuota{trayTotalCard("zh", "usage:today", priced, "usd", 0), windows}, now, nil)
	tips = append(tips, view)
	for _, tip := range tips {
		for _, w := range english {
			if strings.Contains(tip, w) {
				t.Errorf("zh tooltip says %q in English:\n%s", w, tip)
			}
		}
	}
}

// jipairamen on X: Settings' number unit was 万/亿, and the menu bar still
// said K and M. The tray's counts follow it as the Usage page's do, in
// Chinese only (the unit means nothing in English).
func TestTrayCountFollowsChineseUnits(t *testing.T) {
	old := trayChineseUnits
	t.Cleanup(func() { trayChineseUnits = old })
	n := 133_400_000
	for _, c := range []struct {
		units bool
		lang  string
		n     int
		want  string
	}{
		{true, "zh", n, "1.33 亿"},
		{true, "zh", 68_100, "6.8 万"},
		{true, "zh", 9_999, "9999"},
		{true, "en", n, "133M"},
		{false, "zh", n, "133M"},
	} {
		trayChineseUnits = func() bool { return c.units }
		if got := trayCount(c.lang, c.n); got != c.want {
			t.Errorf("trayCount(%q, %d) with units %v = %q, want %q", c.lang, c.n, c.units, got, c.want)
		}
	}
	trayChineseUnits = func() bool { return true }
	today := usage.Totals{Calls: 3, Input: 2_900, Output: 180, CacheRead: 118_000_000}
	if got := trayTotalCard("zh", "usage:today", today, "usd", 0); !strings.HasPrefix(got.Balance, "Σ1.18 亿") || !strings.Contains(got.Name, "1.18 亿 token") {
		t.Errorf("total card = %q / %q", got.Balance, got.Name)
	}
}
