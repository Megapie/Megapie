package settings

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/timezone"
)

// The zones the times of day were typed in (ClockZones). magpie in a UTC
// container read a check-in at 09:00 typed in UTC+8 as 09:00 UTC, 17:00
// for its user (wenruoa, plugins#1346). The Settings page sends the
// browser's zone with every save (clockZone); a time of day the save
// changes is kept with it. A save that sends no zone (the CLI, which runs
// on this computer, an older page) leaves the time it changes on this
// computer's clock.

// The ClockZones keys: each names the setting whose times of day it holds.
const (
	ClockClaudeWarm = "claudeWarmAts"
)

// ClockClaudeWarmOf is the ClockZones key of a Claude account's own time
// of day (ClaudeWarmAtOf).
func ClockClaudeWarmOf(user string) string {
	return "claudeWarmAtOf/" + strings.ToLower(strings.TrimSpace(user))
}

// ClockIn is the zone the times of day key names are read in: the one
// they were set in, else own, the clock's own (time.Local, this
// computer's, as before zones were kept).
func (s Settings) ClockIn(key string, own *time.Location) *time.Location {
	if l, ok := timezone.Named(s.ClockZones[key]); ok {
		return l
	}
	return own
}

// SetClockZone keeps zone (an IANA name) as the one key's times of day
// were set in. None, one this magpie doesn't know, or one on this
// computer's clock keeps none, so the time follows this computer as it
// did: a magpie on the desk goes on following it to another zone.
func (s *Settings) SetClockZone(key, zone string) {
	of := maps.Clone(s.ClockZones)
	if of == nil {
		of = map[string]string{}
	}
	delete(of, key)
	local := time.Local
	if l := timezone.ForClock(strings.TrimSpace(zone), local); l != local {
		of[key] = l.String()
	}
	s.ClockZones = of
	if len(of) == 0 {
		s.ClockZones = nil
	}
}

// ClocksSetIn is the settings page's save, s, over cur: cur's zones, and
// zone (the browser's, "" when the save sent none) for each time of day
// s changes.
func (s *Settings) ClocksSetIn(cur Settings, zone string) {
	s.ClockZones = cur.ClockZones
	for _, c := range []struct {
		key      string
		was, now []string
	}{
		{ClockClaudeWarm, warmList(cur.ClaudeWarmAt, cur.ClaudeWarmAts), warmList(s.ClaudeWarmAt, s.ClaudeWarmAts)},
	} {
		switch {
		case slices.Equal(c.now, []string{""}) || len(c.now) == 0:
			s.SetClockZone(c.key, "") // none set: no zone to keep
		case !slices.Equal(c.was, c.now):
			s.SetClockZone(c.key, zone)
		}
	}
}

// warmList is the times of day a warm-up's at and ats come to, as normal
// keeps them.
func warmList(at string, ats []string) []string {
	if ats == nil && strings.TrimSpace(at) != "" {
		ats = []string{at}
	}
	return clocks(ats)
}

// normalClockZones is s's zones without what can't be read: a zone this
// magpie doesn't know (settings.json edited by hand), or one kept for a
// time of day no longer set.
func normalClockZones(s Settings) map[string]string {
	set := func(k string) bool {
		switch k {
		case ClockClaudeWarm:
			return len(s.ClaudeWarmAts) > 0
		}
		for user, at := range s.ClaudeWarmAtOf {
			if k == ClockClaudeWarmOf(user) {
				return at != "" && at != "off"
			}
		}
		return false
	}
	var out map[string]string
	for k, z := range s.ClockZones {
		if _, ok := timezone.Named(z); ok && set(k) {
			if out == nil {
				out = map[string]string{}
			}
			out[k] = z
		}
	}
	return out
}
