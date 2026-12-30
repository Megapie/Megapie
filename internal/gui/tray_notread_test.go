package gui

import (
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// plugins#1923: the menu bar said a kept 5 hours reset since its reading
// was "100% left". It shows no figure for it, and the tooltip says it
// hasn't been read since its reset, in both languages.
func TestTrayNotReadSince(t *testing.T) {
	now := time.Now()
	asOf, reset, week := now.Add(-90*time.Minute), now.Add(-30*time.Minute), now.Add(72*time.Hour)
	card := provider.SubscriptionQuota{Provider: "agy-plugin", Name: "Antigravity", AsOf: &asOf, Windows: []provider.QuotaWindow{
		{Name: "5 hours", NotReadSince: &reset},
		{Name: "Weekly", Used: 30, ResetsAt: &week},
	}}
	for _, lang := range []string{"en", "zh"} {
		label, tip := trayCardText(lang, card, now, nil)
		if !strings.HasPrefix(label, "—") || strings.Contains(label, "100%") {
			t.Errorf("%s label %q", lang, label)
		}
		if strings.Contains(tip, "100%") || !strings.Contains(tip, TrayText(lang, "reset at %s, not read since", reset.In(time.Local).Format(TrayText(lang, "Jan 2 15:04")))) {
			t.Errorf("%s tip %q", lang, tip)
		}
		if lang != "en" && strings.Contains(tip, "not read since") {
			t.Errorf("%s tip in English: %q", lang, tip)
		}
	}
}
