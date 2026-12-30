package usage

import (
	"time"

	"github.com/yetone/magpie/internal/timezone"
)

// The Usage page buckets its calls by the reader's days and hours, not the
// computer's: `magpie web` read from across an ocean showed a call at 9:00
// in UTC+8 under 1:00 (Outvi V on Discord). The page names its browser's
// zone, and Zone is that zone here.

// Zone is the time zone a browser names (an IANA name such as
// "Asia/Shanghai"), the same *time.Location for every ask of one name, so
// that a Filter holding it is the same cache key each time. A zone that
// keeps this computer's clock, the page on this computer, is time.Local,
// whose answers the tray and the TUI share. An empty name or one this
// computer doesn't know is time.Local: the computer's days, as before.
func Zone(name string) *time.Location {
	return timezone.ForClock(name, time.Local)
}

// loc is the zone f reads its days in: the reader's, else this computer's.
func (f Filter) loc() *time.Location {
	if f.Zone != nil {
		return f.Zone
	}
	return Zone("")
}

// localNow is now in this computer's days (Zone("")): where nothing names a
// reader's zone, the TUI, the CLI and the tray.
func localNow() time.Time { return Clock().In(Zone("")) }
