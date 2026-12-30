package sessions

import (
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// piDesktopSchema is the sessions table as PI-Desktop's host-core makes it
// (crates/host-core/src/db/schema.rs).
const piDesktopSchema = `CREATE TABLE sessions (
  id          TEXT PRIMARY KEY,
  title       TEXT NOT NULL DEFAULT '',
  project_id  INTEGER,
  provider_id TEXT,
  model_id    TEXT,
  mode        TEXT NOT NULL DEFAULT 'agent',
  title_source TEXT NOT NULL DEFAULT 'legacy'
               CHECK (title_source IN ('legacy', 'default', 'manual', 'generated')),
  source      TEXT,
  deleted_at  INTEGER,
  pinned      INTEGER NOT NULL DEFAULT 0,
  last_seq    INTEGER NOT NULL DEFAULT 0,
  created_at  INTEGER NOT NULL,
  updated_at  INTEGER NOT NULL
)`

// PI-Desktop's data folder is the one it uses itself (resolveDataDir and
// storage-location.json, v0.23.0): $PI_DESKTOP_DATA_DIR, else the data
// root Settings › Storage moved it to, else ~/.pi-desktop, on each system
// with that system's userData. A relative $PI_DESKTOP_DATA_DIR, or a
// storage-location.json PI-Desktop wouldn't start with, is no folder at
// all: magpie can't tell which one it uses.
func TestPIDesktopDataFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PI_DESKTOP_DATA_DIR", "")
	t.Setenv("APPDATA", filepath.Join(home, "Roaming"))
	t.Setenv("XDG_CONFIG_HOME", "")
	for goos, want := range map[string]string{
		"darwin":  filepath.Join(home, "Library", "Application Support"),
		"windows": filepath.Join(home, "Roaming"),
		"linux":   filepath.Join(home, ".config"),
	} {
		if got := PIDesktopAppData(goos, home); got != want {
			t.Errorf("%s: userData's folder %q, want %q", goos, got, want)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	if got := PIDesktopAppData("linux", home); got != filepath.Join(home, "xdg") {
		t.Errorf("linux with XDG_CONFIG_HOME: %q", got)
	}

	appData := filepath.Join(home, "ad")
	def := filepath.Join(home, ".pi-desktop")
	if d, err := PIDesktopDataIn("darwin", home, appData); err != nil || d != def {
		t.Fatalf("no storage-location.json: %q %v", d, err)
	}
	loc := filepath.Join(appData, "PI-Desktop", "storage-location.json")
	os.MkdirAll(filepath.Dir(loc), 0o755)
	moved := filepath.Join(home, "Moved", "PI data")
	os.WriteFile(loc, []byte(`{"version":1,"roots":{"data":`+strconv.Quote(moved)+`,"browser":"/b"},"backups":[]}`), 0o644)
	if d, err := PIDesktopDataIn(runtime.GOOS, home, appData); err != nil || d != moved {
		t.Fatalf("moved in Settings › Storage: %q %v", d, err)
	}
	if d, err := PIDesktopDataIn("windows", home, appData); err == nil && runtime.GOOS != "windows" {
		t.Fatalf("a Unix path read as Windows': %q", d)
	}
	os.WriteFile(loc, []byte(`{"version":1,"roots":{"data":"D:\\PI\\data","browser":"D:\\PI\\b"}}`), 0o644)
	if d, err := PIDesktopDataIn("windows", home, appData); err != nil || d != `D:\PI\data` {
		t.Fatalf("on Windows: %q %v", d, err)
	}
	for _, bad := range []string{`{"version":1,"roots":{"data":"rel/dir"}}`, `{"version":2,"roots":{"data":"/x"}}`, `{"version":1}`, `{"version":1,"roots":`, ``} {
		os.WriteFile(loc, []byte(bad), 0o644)
		if d, err := PIDesktopDataIn("darwin", home, appData); err == nil {
			t.Errorf("%q: read as %q, want unknown", bad, d)
		}
	}
	os.WriteFile(loc, []byte(`{"version":1,"roots":{"data":"/x","browser":"/b"}}`), 0o644)
	env := filepath.Join(home, "env data")
	t.Setenv("PI_DESKTOP_DATA_DIR", "  "+env+" ")
	if d, err := PIDesktopDataIn("darwin", home, appData); err != nil || d != env {
		t.Fatalf("$PI_DESKTOP_DATA_DIR over storage-location.json: %q %v", d, err)
	}
	t.Setenv("PI_DESKTOP_DATA_DIR", "rel/data")
	if d, err := PIDesktopDataIn("darwin", home, appData); err == nil {
		t.Fatalf("a relative $PI_DESKTOP_DATA_DIR read as %q, want unknown", d)
	}
}

// PI-Desktop's names are known for the database they were read from: one
// in another folder, of the same size and time, is read for its own
// names, and a new start (Reset) reads them again (#9593's sibling: an
// answer kept for another place).
func TestPIDesktopTitlesAreTheirFoldersOwn(t *testing.T) {
	setup(t)
	held := piDesktopTitlesHeld
	t.Cleanup(func() { piDesktopTitlesHeld = held; forgetPIDesktopTitles() })
	forgetPIDesktopTitles()
	at := time.Now().Add(-time.Hour)
	made := func(title string) string {
		dir := t.TempDir()
		path := filepath.Join(dir, "pi.sqlite")
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{piDesktopSchema,
			`INSERT INTO sessions (id, title, title_source, created_at, updated_at) VALUES ('chat-0001', '` + title + `', 'manual', 1, 2)`,
		} {
			if _, err := db.Exec(q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		db.Close()
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	one, other := made("Plan A"), made("Plan B")
	a, _ := os.Stat(filepath.Join(one, "pi.sqlite"))
	b, _ := os.Stat(filepath.Join(other, "pi.sqlite"))
	if a.Size() != b.Size() || !a.ModTime().Equal(b.ModTime()) {
		t.Fatalf("the two databases differ in size or time (%d, %d): the case tests nothing", a.Size(), b.Size())
	}

	piDesktopTitlesHeld = 0
	t.Setenv("PI_DESKTOP_DATA_DIR", one)
	if got := PIDesktopTitles([]string{"chat-0001"})["chat-0001"]; got != "Plan A" {
		t.Fatalf("titled %q, want Plan A", got)
	}
	t.Setenv("PI_DESKTOP_DATA_DIR", other)
	if got := PIDesktopTitles([]string{"chat-0001"})["chat-0001"]; got != "Plan B" {
		t.Errorf("another folder's database of the same size and time: titled %q, want Plan B", got)
	}

	piDesktopTitlesHeld = time.Hour
	t.Setenv("PI_DESKTOP_DATA_DIR", t.TempDir())
	Reset()
	if got := PIDesktopTitles([]string{"chat-0001"}); len(got) != 0 {
		t.Errorf("a new start with no database: titled %v, the last folder's", got)
	}
}
