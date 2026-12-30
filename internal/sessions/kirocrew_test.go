package sessions

import (
	"path/filepath"

	"testing"
)

const crewMeta = `{"_type": "metadata", "title": "Review", "project": "/work/app", "created_at": "2026-12-01T08:00:00.123456+08:00", "updated_at": "2026-12-01T08:00:02.123456+08:00"}`

// Polls reuse only the file check. A changed header must be read again
// even when the file keeps its name.
func TestKiroCrewHeaderRefresh(t *testing.T) {
	setupCalls(t)
	home := t.TempDir()
	t.Setenv("KIROCREW_HOME", home)
	path := filepath.Join(home, "sessions", "one.jsonl")
	writeLines(t, path, crewMeta, `{"role":"user","content":"original"}`)
	c := &readCounter{n: map[string]int{}}
	scanHook = func(p string, _ int64) { c.saw(p) }
	t.Cleanup(func() { scanHook = nil })
	if fs := kiroCrewFiles(); len(fs) != 1 || len(c.take()) != 1 {
		t.Fatal("initial header not read")
	}
	if fs := kiroCrewFiles(); len(fs) != 1 || len(c.take()) != 0 {
		t.Fatal("unchanged file reopened")
	}
	writeLines(t, path, `{"_type":"something_else"}`, `{"role":"user","content":"unrelated"}`)
	if fs := kiroCrewFiles(); len(fs) != 0 {
		t.Fatal("stale header still listed")
	}
	writeLines(t, path, crewMeta)
	if fs := kiroCrewFiles(); len(fs) != 0 {
		t.Fatal("listed before the first message")
	}
	appendText(t, path, `{"role":"user","content":"ready"}`+"\n")
	if fs := kiroCrewFiles(); len(fs) != 1 {
		t.Fatal("first message missed")
	}
}
