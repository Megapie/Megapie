package gui

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// The warm-up (warmSessions) reads the whole history as the window opens,
// so that the Sessions and Usage pages find their indexes on disk up to
// date. What it kept in memory went two minutes later, when no page had
// asked. Every open paid for it all the same: over 8.4k sessions a window
// left on its first page took magpie from 49 MB to 186 MB for those
// minutes, 267 MB at the most, and 2.3 s of CPU, where a page first opened
// without it waits 0.2 to 0.9 s longer. Warm once per build or after
// warmFresh. Release the results unless a page has asked for them.

// warmFresh is how old the last warm-up may be before another, so that a
// page's first open has about a day's sessions to catch up with at most.
const warmFresh = 24 * time.Hour

// warmStampPath is the file the last warm-up left: which build it was,
// and, by the file's time, when it ended. It is beside the indexes, so
// a cache folder cleared takes it along.
func warmStampPath() string {
	return filepath.Join(filepath.Dir(sessions.CachePath()), "warmed")
}

// warmBuild tells this build from another, a developer's with the same
// Version included; "" when it can't be told.
var warmBuild = func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	st, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s %d %d\n", Version, st.Size(), st.ModTime().UnixNano())
}

// warmDue is whether the indexes may be far behind the history at now.
func warmDue(now time.Time) bool {
	st, err := os.Stat(warmStampPath())
	if err != nil {
		return true
	}
	// a time still to come is a clock that was wrong: not to be trusted
	if age := now.Sub(st.ModTime()); age < 0 || age > warmFresh {
		return true
	}
	b, err := os.ReadFile(warmStampPath())
	build := warmBuild()
	return err != nil || build == "" || string(b) != build
}

// stampWarm notes that this build's warm-up has just ended.
func stampWarm() {
	build := warmBuild()
	if build == "" {
		return
	}
	// one that can't be written has the next open warm up again. The same
	// bytes aren't written a second time, so the time is set by itself: a
	// day after its first warm-up, a build warmed up at every open.
	if path := warmStampPath(); edit.WriteAtomic(path, []byte(build)) == nil {
		now := time.Now()
		_ = os.Chtimes(path, now, now)
	}
}

var historyAsked atomic.Uint32

const (
	askedRequests uint32 = 1 << iota
	// askedUsage is the Usage page's Overview (/api/usage), whose totals
	// the index on disk has: none of the calls is needed for it
	askedUsage
)

func letWarmGo() {
	if historyAsked.Load()&askedRequests == 0 {
		usage.ForgetRequests()
	}
}

// pagesAsked is whether a Sessions or Usage page's read is in flight, or
// has ended since pageReads had counted completed of them.
func pagesAsked(completed uint64) bool {
	pageReads.Lock()
	defer pageReads.Unlock()
	return pageReads.n != 0 || pageReads.completed != completed
}

func forgetHistory() bool {
	parses := sessions.ForgetParses()
	return usage.ForgetPages() || parses
}
