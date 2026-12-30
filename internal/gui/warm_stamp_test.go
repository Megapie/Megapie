package gui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// warmHere gives the warm-up a cache folder of its own and no wait, and
// returns how many of the pages it reads for were asked about: 0 when it
// read nothing.
func warmHere(t *testing.T) (steps *int) {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(warmStampPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	steps = new(int)
	after, shown, build := warmAfter, pageShown, warmBuild
	asked, over := historyAsked.Load(), coldTurns.over.Load()
	warmAfter = 0
	pageShown = func(id string) bool { *steps++; return id == "usage" }
	historyAsked.Store(0)
	coldTurns.over.Store(false)
	t.Cleanup(func() {
		warmAfter, pageShown, warmBuild = after, shown, build
		historyAsked.Store(asked)
		coldTurns.over.Store(over)
	})
	return steps
}

// no history: 49 MB became 190 MB for a page that shows none of it.
func TestWarmUpOncePerBuildAndDay(t *testing.T) {
	stamped := func(t *testing.T, build string, age time.Duration) {
		if err := os.WriteFile(warmStampPath(), []byte(build), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(warmStampPath(), at, at); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name  string
		stamp func(t *testing.T)
		warms bool
	}{
		{"never warmed", func(*testing.T) {}, true},
		{"an hour ago", func(t *testing.T) { stamped(t, warmBuild(), time.Hour) }, false},
		{"23 hours ago", func(t *testing.T) { stamped(t, warmBuild(), 23*time.Hour) }, false},
		{"25 hours ago", func(t *testing.T) { stamped(t, warmBuild(), 25*time.Hour) }, true},
		{"a time to come", func(t *testing.T) { stamped(t, warmBuild(), -time.Hour) }, true},
		{"by another build", func(t *testing.T) { stamped(t, warmBuild()+"x", time.Hour) }, true},
		{"by a build that can't be told", func(t *testing.T) {
			warmBuild = func() string { return "" }
			stamped(t, "", time.Hour)
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			steps := warmHere(t)
			c.stamp(t)
			warmHistory()
			if warmed := *steps > 0; warmed != c.warms {
				t.Fatalf("read the history: %v, want %v", warmed, c.warms)
			}
			// the first build of Codex's effort waits for it (codexEffortNow)
			if !coldTurns.over.Load() {
				t.Fatal("the pages' first asks still take turns")
			}
			if warmBuild() != "" && warmDue(time.Now()) {
				t.Fatal("the next window would read it again")
			}
		})
	}
}

// A new catalog's days are counted again after the warm-up has read the
// history, not beside it (#2278).
func TestWarmUpHoldsRecounts(t *testing.T) {
	warmHere(t)
	hold, shown := holdRecounts, pageShown
	t.Cleanup(func() { holdRecounts = hold })
	holds, held, read := 0, 0, 0
	holdRecounts = func() func() {
		holds++
		held++
		return func() { held-- }
	}
	pageShown = func(id string) bool {
		read++
		if held != 1 {
			t.Error("the history is read with the counts let go")
		}
		return shown(id)
	}
	warmHistory()
	if read == 0 || holds != 1 || held != 0 {
		t.Errorf("%d pages read for, held %d times, %d left", read, holds, held)
	}
	// one that isn't due holds nothing
	warmHistory()
	if holds != 1 {
		t.Errorf("held %d times, want once", holds)
	}
}

// Only a page that shows the history keeps it: the sidebar asks for
// /api/usage/groups on every page.
func TestHistoryAskedByItsPagesOnly(t *testing.T) {
	warmHere(t)
	answer := func(http.ResponseWriter, *http.Request) {}
	for _, c := range []struct {
		path  string
		h     http.Handler
		asked uint32
	}{
		{"/api/state", held(http.HandlerFunc(answer)), 0},
		{"/api/usage/groups", held(http.HandlerFunc(answer)), 0},
		{"/api/usage", coldTurn(answer), askedUsage},
		{"/api/usage/requests", coldTurn(answer), askedRequests},
		{"/api/usage/heatmap", coldTurn(answer), askedRequests},
	} {
		historyAsked.Store(0)
		c.h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", c.path, nil))
		if historyAsked.Load() != c.asked {
			t.Errorf("%s: history asked = %03b, want %03b", c.path, historyAsked.Load(), c.asked)
		}
	}
}

// A cache folder that can't be written has every window warm up, as
// before there was a stamp: its indexes can't be written either.
func TestWarmUpWithoutAStamp(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("the folder can be written all the same")
	}
	steps := warmHere(t)
	dir := filepath.Dir(warmStampPath())
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	warmHistory()
	first := *steps
	warmHistory()
	if first == 0 || *steps != 2*first {
		t.Fatalf("read the history %d then %d times, want both", first, *steps-first)
	}
}
