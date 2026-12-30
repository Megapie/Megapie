package provider

import (
	"testing"
	"time"
)

func TestWithWindowStarts(t *testing.T) {
	now := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	reset := now.Add(2 * time.Hour)
	monthEnd := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
	readAt := now.Add(-time.Hour)
	qs := []SubscriptionQuota{{Name: "A", ReadAt: &readAt, Windows: []QuotaWindow{
		{Name: "5-hour", ResetsAt: &reset, Span: 5 * time.Hour},
		{Name: "Monthly", ResetsAt: &monthEnd},
		{Name: "Seconds", ResetSecs: 3600, Span: 2 * time.Hour},
		{Name: "Credits", ResetsAt: &reset},
		{Name: "Daily", Unlimited: true, ResetsAt: &reset},
	}}, {Name: "B"}}
	got := WithWindowStarts(qs, now)

	ws := got[0].Windows
	if ws[0].StartsAt == nil || !ws[0].StartsAt.Equal(reset.Add(-5*time.Hour)) {
		t.Errorf("5-hour start %v", ws[0].StartsAt)
	}
	if ws[1].StartsAt == nil || !ws[1].StartsAt.Equal(time.Date(2026, 9, 15, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("monthly start %v", ws[1].StartsAt)
	}
	// ResetSecs counts from when the card was read, not from now
	if ws[2].StartsAt == nil || !ws[2].StartsAt.Equal(readAt.Add(-time.Hour)) {
		t.Errorf("seconds start %v", ws[2].StartsAt)
	}
	if ws[3].StartsAt != nil || ws[4].StartsAt != nil {
		t.Errorf("unknown span or no limit given a start: %v %v", ws[3].StartsAt, ws[4].StartsAt)
	}
	if len(got) != 2 || got[1].Name != "B" {
		t.Errorf("cards %+v", got)
	}
	// the caches' own cards are left as they were
	for _, w := range qs[0].Windows {
		if w.StartsAt != nil {
			t.Fatalf("input window %q given a start", w.Name)
		}
	}
}

// The Usage table puts a window in the column of its length (LotusDecoder
// on X): the period sent is the vendor's span, else what the name says, else
// an Antigravity model's 5 hours; none for a name of no length, and the
// windows the caches share are left as they were.
func TestWithWindowPeriods(t *testing.T) {
	week := 7 * 24 * time.Hour
	qs := []SubscriptionQuota{{Provider: "x", Windows: []QuotaWindow{
		{Name: "Weekly", Span: week},
		{Name: "5 hours"},
		{Name: "Month", Span: 30 * 24 * time.Hour},
		{Name: "Claude Sonnet 4.6", Family: "Claude", Model: "claude-sonnet-4-6"},
		{Name: "Grok Bot", Span: week, Aside: true},
		{Name: "Cursor Models"},
	}}, {Provider: "y"}}
	got := WithWindowPeriods(qs)
	want := []int64{604800, 18000, 2592000, 18000, 604800, 0}
	for i, w := range got[0].Windows {
		if w.Period != want[i] {
			t.Errorf("%s: period %d, want %d", w.Name, w.Period, want[i])
		}
	}
	for _, w := range qs[0].Windows {
		if w.Period != 0 {
			t.Fatalf("%s: the shared window was written: %d", w.Name, w.Period)
		}
	}
	if len(got) != 2 || got[1].Provider != "y" {
		t.Fatalf("quotas: %+v", got)
	}
}

// The Providers page's meters get each window's start too (fysly on X):
// a weekly window one day after its reset began a day ago; a window of no
// known length gets none, and the readings given are left as they were.
func TestWithWindowStartsOf(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	reset := now.Add(6 * 24 * time.Hour)
	in := map[string]SubscriptionQuota{
		"a@x": {Windows: []QuotaWindow{{Name: "Weekly", Used: 20, ResetsAt: &reset}, {Name: "Credits", Used: 5, ResetsAt: &reset}}},
		"b@x": {Error: "401"},
	}
	got := WithWindowStartsOf(in, now)
	ws := got["a@x"].Windows
	if ws[0].StartsAt == nil || !ws[0].StartsAt.Equal(now.Add(-24*time.Hour)) {
		t.Fatalf("weekly start %v, want a day ago", ws[0].StartsAt)
	}
	if ws[1].StartsAt != nil {
		t.Errorf("a window of no known length given a start: %v", ws[1].StartsAt)
	}
	if got["b@x"].Error != "401" || len(got) != 2 {
		t.Errorf("readings %+v", got)
	}
	if in["a@x"].Windows[0].StartsAt != nil {
		t.Error("the readings given were changed")
	}
	if WithWindowStartsOf(nil, now) != nil {
		t.Error("nil readings made into some")
	}
}
