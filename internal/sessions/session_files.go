package sessions

import (
	"errors"

	"os"
	"path/filepath"

	"time"
)

const ActiveWindow = time.Minute

// ErrActive is a session still being written: its agent may be running it.
var ErrActive = errors.New("the session was written to in the last minute; it may still be running")

func readFor(all []file, want func(*file) bool) {
	var stale []file
	for i := range all {
		if f := &all[i]; want(f) && !f.cold {
			if s := cache[f.path]; unread(f, s) || unnamed(f, s) {
				stale = append(stale, *f)
			}
		}
	}
	refresh(stale, all)
}

// idInFile says which agents' session ids are read from inside the
// session's file, not taken from its name (as assemble does). ZCode's are:
// its database rows are the files, a fork's and a subagent's filed under
// the session they ran in (ocRoots), which a request names by their own ids
// (subIDs, zcodeBareID).
func idInFile(agent string) bool {
	switch agent {
	case "codex", "pi", "raft", "cindy", "stepcode", "omp", "dsh", "grok", "droid", "zcode":
		return true
	}
	return false
}

func listed(s *Session) {
	if s.Resume == "" && !s.ReadOnly {
		s.Resume = resumeFor(s.Agent, s.ID, s.Cwd, s.Path)
	}

}

// recent says whether p, or anything in it, was written within ActiveWindow.
func recent(p string, now time.Time) bool {
	hot := false
	filepath.WalkDir(p, func(q string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if fi, err := d.Info(); err == nil && now.Sub(fi.ModTime()) < ActiveWindow {
			hot = true
			return filepath.SkipAll
		}
		return nil
	})
	return hot
}
