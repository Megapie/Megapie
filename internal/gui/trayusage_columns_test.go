package gui

import (
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gui/internal/uitest"
	"github.com/yetone/magpie/internal/provider"
)

// Every window a card has is in the menu bar, not its first two
// (jen_celeus on X: Antigravity's four windows, two shown): the Mac draws
// them in columns of two (mpRows), the shortest first, so the first
// column is the 5-hour windows, the second the weekly ones. Windows
// picked in Settings › Menu bar windows are still the only ones shown,
// however many.
func TestTrayEveryWindow(t *testing.T) {
	now := time.Date(2026, 11, 15, 3, 0, 0, 0, time.UTC)
	q := uitest.AntigravityPools()
	cells, label, _ := TrayCardsView("en", []provider.SubscriptionQuota{q}, now, nil)
	if len(cells) != 1 || !slices.Equal(cells[0].Rows, []string{"40%", "100%", "12%", "63%"}) {
		t.Fatalf("cells %+v", cells)
	}
	if label != "40% · 100% · 12% · 63%" {
		t.Fatalf("label %q", label)
	}
	var kinds []string
	for _, w := range WithTrayKinds([]provider.SubscriptionQuota{q})[0].Windows {
		kinds = append(kinds, w.TrayKind)
	}
	for _, tc := range []struct {
		pick []string
		rows []string
	}{
		{[]string{kinds[1], kinds[3], kinds[0]}, []string{"40%", "100%", "12%"}},
		{[]string{kinds[0], kinds[2]}, []string{"12%", "63%"}},
		{[]string{kinds[2]}, []string{"63%"}},
	} {
		cells, _, _ := TrayCardsView("en", []provider.SubscriptionQuota{q}, now, map[string][]string{"antigravity": tc.pick})
		if len(cells) != 1 || !slices.Equal(cells[0].Rows, tc.rows) {
			t.Errorf("picked %q: rows %q, want %q", tc.pick, cells[0].Rows, tc.rows)
		}
	}
}
