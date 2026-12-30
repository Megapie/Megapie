package settings

import (
	"maps"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/testenv"
)

// A zone is kept for a time of day only where it is another clock than
// this computer's (plugins#1346: the browser in Shanghai, magpie in UTC).
// The computer's own, or none, keeps none: a magpie on the desk follows
// the computer to another zone as it did.
func TestSetClockZone(t *testing.T) {
	testenv.Zone(t, time.UTC)
	var s Settings
	s.SetClockZone(ClockClaudeWarm, "Asia/Shanghai")
	if got := s.ClockIn(ClockClaudeWarm, time.Local).String(); got != "Asia/Shanghai" {
		t.Fatalf("read in %s", got)
	}
	for _, z := range []string{"", "Etc/UTC", "UTC", "Nowhere/Else"} {
		s.SetClockZone(ClockClaudeWarm, "Asia/Shanghai")
		s.SetClockZone(ClockClaudeWarm, z)
		if s.ClockZones != nil || s.ClockIn(ClockClaudeWarm, time.Local) != time.Local {
			t.Fatalf("%q kept %v", z, s.ClockZones)
		}
	}
	shanghai, _ := time.LoadLocation("Asia/Shanghai")
	testenv.Zone(t, shanghai)
	if s.SetClockZone(ClockClaudeWarm, "Asia/Shanghai"); s.ClockZones != nil {
		t.Fatalf("the computer's own zone kept: %v", s.ClockZones)
	}
}

// The page's save keeps its zone for each time of day it changes, and
// cur's for the rest; one sent with no zone (the CLI) is on the
// computer's clock; one taken away keeps none.
func TestClocksSetIn(t *testing.T) {
	testenv.Zone(t, time.UTC)
	cur := Settings{ClaudeWarmAt: "09:00", ClockZones: map[string]string{ClockClaudeWarm: "America/New_York"}}
	in := cur
	in.ClaudeWarmAt = "9:30"
	in.ClocksSetIn(cur, "Asia/Shanghai")
	if want := map[string]string{ClockClaudeWarm: "Asia/Shanghai"}; !maps.Equal(in.ClockZones, want) {
		t.Fatalf("zones %v, want %v", in.ClockZones, want)
	}
	// the same time as it came again keeps its zone
	again := in
	again.ClaudeWarmAt = "09:30"
	again.ClocksSetIn(in.normal(), "Europe/Paris")
	if again.ClockZones[ClockClaudeWarm] != "Asia/Shanghai" {
		t.Fatalf("an unchanged time took the save's zone: %v", again.ClockZones)
	}
	// the CLI: no zone sent
	cli := in
	cli.ClaudeWarmAt = "07:00"
	cli.ClocksSetIn(in, "")
	if len(cli.ClockZones) != 0 {
		t.Fatalf("zones after changing the time without a zone: %v", cli.ClockZones)
	}
	// taken away: no zone left for it, in the save and in the file
	off := in
	off.ClaudeWarmAt = ""
	off.ClocksSetIn(in, "Asia/Shanghai")
	if _, ok := off.normal().ClockZones[ClockClaudeWarm]; ok {
		t.Fatalf("a zone kept for no time: %v", off.ClockZones)
	}
}

// What can't be read is dropped: a zone this magpie doesn't know, one for
// a time of day not set; an account's own is kept with its time.
func TestNormalClockZones(t *testing.T) {
	s := Settings{
		ClaudeWarmAtOf: map[string]string{"C@x ": "9:30", "d@x": "off"},
		ClockZones: map[string]string{"oldTime": "Asia/Tokyo",
			ClockClaudeWarm:          "Mars/Olympus",
			ClockClaudeWarmOf("c@x"): "Asia/Tokyo", ClockClaudeWarmOf("d@x"): "Asia/Tokyo", ClockClaudeWarmOf("a@x"): "Asia/Tokyo"}}.normal()
	if s.ClaudeWarmAtOf["c@x"] != "09:30" || s.ClaudeWarmAtOf["d@x"] != "off" || len(s.ClaudeWarmAtOf) != 2 {
		t.Fatalf("claude's own times %v", s.ClaudeWarmAtOf)
	}
	if want := map[string]string{"claudeWarmAtOf/c@x": "Asia/Tokyo"}; !maps.Equal(s.ClockZones, want) {
		t.Fatalf("zones %v, want %v", s.ClockZones, want)
	}
}

func BenchmarkClockZoneOnSave(b *testing.B) {
	var s Settings
	b.ReportAllocs()
	for b.Loop() {
		s.SetClockZone(ClockClaudeWarm, "Etc/UTC")
	}
}
