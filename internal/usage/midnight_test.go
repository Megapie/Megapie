package usage

import (
	"slices"
	"testing"
	"time"
)

func TestUsageRollsOverAtMidnight(t *testing.T) {
	pageHome(t)
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skip(err)
	}
	midnight := time.Date(2026, 9, 30, 0, 0, 0, 0, loc)
	early := time.Date(2026, 9, 30, 4, 30, 0, 0, loc)
	now := time.Date(2026, 9, 30, 5, 0, 0, 0, loc)
	holdClock(t, midnight.Add(-time.Second))
	Append(Record{Agent: "claude", Provider: "openai", Model: "m", Input: 10, Status: 200})
	holdClock(t, midnight)
	Append(Record{Agent: "claude", Provider: "openai", Model: "m", Input: 10, Status: 200})
	holdClock(t, early)
	Append(Record{Agent: "claude", Provider: "openai", Model: "m", Input: 10, Status: 200})
	holdClock(t, now)

	v := Zone("Asia/Shanghai")
	f := Filter{Zone: v}
	if got := SummarizeTopIn(Today, 10, v).Calls; got != 2 {
		t.Errorf("summary today has %d calls", got)
	}
	if got := QueryPage(Today, f, 0, 10).Total; got != 2 {
		t.Errorf("requests today has %d calls", got)
	}
	if got := len(LedgerOf(Today, f).Rows); got != 2 {
		t.Errorf("ledger today has %d rows", got)
	}
	days := map[string]int{}
	for _, d := range HeatmapOf(f).Days {
		days[d.Date] = d.Calls
	}
	if len(days) != 2 || days["2026-09-29"] != 1 || days["2026-09-30"] != 2 {
		t.Errorf("heatmap days %v", days)
	}
	for date, want := range map[string]int{"2026-09-29": 1, "2026-09-30": 2} {
		if got := QueryPage(All, Filter{Zone: v, Day: date}, 0, 10).Total; got != want {
			t.Errorf("day %s has %d calls, want %d", date, got, want)
		}
	}
	var hours []string
	today := SummarizeTopIn(Today, 10, v)
	if len(today.Series) == 0 || today.Series[0].Label != "00" {
		t.Fatalf("expected midnight as first hour: %v", today.Series)
	}
	for _, p := range today.Series {
		if p.Calls > 0 {
			hours = append(hours, p.Label)
		}
	}
	if !slices.Equal(hours, []string{"00", "04"}) {
		t.Errorf("chart hours %v", hours)
	}
	week := map[string]int{}
	for _, p := range SummarizeTopIn(Week, 10, v).Series {
		if p.Calls > 0 {
			week[p.Label] = p.Calls
		}
	}
	if len(week) != 2 || week["Sep 29"] != 1 || week["Sep 30"] != 2 {
		t.Errorf("week %v", week)
	}
}
