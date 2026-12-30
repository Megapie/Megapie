// Package timezone shares named clocks between settings, routing and usage.
package timezone

import (
	"sync"
	"time"

	_ "time/tzdata" // Windows has no IANA database.
)

var zones sync.Map // name → zone

type zone struct {
	loc   *time.Location
	local *time.Location
	year  int
	same  bool
}

// Named returns the same location for an IANA name on every call.
// "" and "Local" name no particular place.
func Named(name string) (*time.Location, bool) {
	z, ok := lookup(name)
	return z.loc, ok
}

func lookup(name string) (zone, bool) {
	if name == "" || name == "Local" {
		return zone{}, false
	}
	if v, ok := zones.Load(name); ok {
		return v.(zone), true
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return zone{}, false
	}
	v, _ := zones.LoadOrStore(name, zone{loc: loc})
	return v.(zone), true
}

// ForClock uses local for an unknown name or a zone that keeps the same
// hours. The latter lets the browser and the tray share usage results.
func ForClock(name string, local *time.Location) *time.Location {
	z, ok := lookup(name)
	if !ok || z.loc == local {
		return local
	}
	year := time.Now().Year()
	if z.local != local || z.year != year {
		z.local, z.year = local, year
		z.same = sameClock(z.loc, local, year)
		zones.Store(name, z)
	}
	if z.same {
		return local
	}
	return z.loc
}

// Compare offsets through daylight-saving changes, including the years
// covered by the usage heatmap. A system zone can have no IANA name.
func sameClock(a, b *time.Location, year int) bool {
	end := time.Date(year+2, time.January, 1, 0, 0, 0, 0, time.UTC)
	for t := time.Date(year-3, time.January, 1, 0, 0, 0, 0, time.UTC); t.Before(end); t = t.Add(12 * time.Hour) {
		_, oa := t.In(a).Zone()
		_, ob := t.In(b).Zone()
		if oa != ob {
			return false
		}
	}
	return true
}
