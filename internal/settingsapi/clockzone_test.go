package settingsapi

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

// plugins#1346: the Settings page sends the browser's zone (clockZone)
// with its save, and the check-in time it changes is kept with it, so a
// magpie in a UTC container reads 09:00 typed in Shanghai there. The
// CLI's save sends none: the time it sets is on this computer's clock.
func TestSaveKeepsTheClockZone(t *testing.T) {
	home(t)
	testenv.Zone(t, time.UTC)
	cur := settings.Defaults()
	page, _ := json.Marshal(map[string]any{"claudeWarmAts": []string{"09:00"}, "clockZone": "Asia/Shanghai"})
	in, err := Merge(page, cur, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := in.ClockIn(settings.ClockClaudeWarm, time.Local).String(); got != "Asia/Shanghai" {
		t.Fatalf("the page's time is read in %s", got)
	}
	// a save that leaves the time as it was keeps its zone
	page2, _ := json.Marshal(map[string]any{"claudeWarmAts": []string{"09:00"}, "theme": "dark", "clockZone": "Europe/Paris"})
	again, err := Merge(page2, in, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.ClockZones[settings.ClockClaudeWarm]; got != "Asia/Shanghai" {
		t.Fatalf("an unchanged time moved to %q", got)
	}
	// magpie settings set claudeWarmAts 10:00
	set := func(key, value string) settings.Settings {
		t.Helper()
		if err := settings.Save(in); err != nil {
			t.Fatal(err)
		}
		if err := Set(key, json.RawMessage(value)); err != nil {
			t.Fatal(err)
		}
		return settings.Load()
	}
	cli := set("claudeWarmAts", `["10:00"]`)
	if len(cli.ClaudeWarmAts) != 1 || cli.ClaudeWarmAts[0] != "10:00" || cli.ClockIn(settings.ClockClaudeWarm, time.Local) != time.Local {
		t.Fatalf("the CLI's %q is read in %v", cli.ClaudeWarmAts, cli.ClockZones)
	}
	// and the CLI setting another key leaves the page's zone be
	if other := set("theme", `"light"`); other.ClockZones[settings.ClockClaudeWarm] != "Asia/Shanghai" {
		t.Fatalf("another key's save took the zone away: %v", other.ClockZones)
	}
}
