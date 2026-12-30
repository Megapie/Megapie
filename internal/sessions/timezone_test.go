package sessions

import (
	"testing"
	"time"

	"github.com/yetone/magpie/internal/testenv"
)

func TestSessionDaysFollowSystemZone(t *testing.T) {
	name := "America/Los_Angeles"
	at := time.Date(2026, 9, 30, 3, 0, 0, 0, time.UTC)
	mine := at.In(time.Local).Format(time.DateOnly)
	if mine == "2026-09-29" {
		name = "Asia/Tokyo"
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skip(err)
	}
	theirs := at.In(loc).Format(time.DateOnly)

	replies := func(s *state, date string) int {
		if d := s.Days.of(date); d != nil {
			return d.Replies
		}
		return 0
	}
	parse := func() *state {
		s := &state{}
		claudeLine(s, claudeUsageLine(at, "a", "req-a", "m", Tokens{10, 2, 0, 0, 0}, "", false), true)
		return s
	}
	before := zone()
	if s := parse(); replies(s, mine) != 1 {
		t.Fatalf("unset: the reply is not %s's, the computer's", mine)
	}
	testenv.Zone(t, loc)
	if zone() == before {
		t.Errorf("the cache's zone is %s with %s set, as for the computer's: its parses would be kept", before, name)
	}
	s := parse()
	if replies(s, theirs) != 1 || replies(s, mine) != 0 {
		t.Errorf("set to %s: the reply is not %s's", name, theirs)
	}
	if d := dateOf(at); d != theirs {
		t.Errorf("dateOf = %s, want %s", d, theirs)
	}
}
