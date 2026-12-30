package sessions

import (
	"database/sql"

	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// cursorTempDir gives the test a temp folder of its own: TMPDIR is
// os.TempDir on Unix, TMP and TEMP on Windows, where a TMPDIR alone left
// TestCursorLeftCopiesSwept's copy in the real temp folder for the next
// test to count.
func cursorTempDir(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, d)
	}
}

func cursorTempCopies(t *testing.T) []string {
	t.Helper()
	d, _ := filepath.Glob(filepath.Join(os.TempDir(), "magpie-cursor-*"))
	return d
}

// A copy left by a magpie that was killed mid-read is removed; one a
// running magpie made a moment ago is not.
func TestCursorLeftCopiesSwept(t *testing.T) {
	cursorTempDir(t)
	left := filepath.Join(os.TempDir(), "magpie-cursor-left")
	fresh := filepath.Join(os.TempDir(), "magpie-cursor-fresh")
	for _, d := range []string{left, fresh} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "store.db"), make([]byte, 1024), 0600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * cursorSnapStale)
	if err := os.Chtimes(left, old, old); err != nil {
		t.Fatal(err)
	}
	sweepCursorSnaps()
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Fatalf("a left copy is still there: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("a copy in use was removed: %v", err)
	}
}

// #10951: OpenLiveReadOnly opens a running desktop app's WAL+SHM SQLite
// database in place without copying it to %TEMP%\magpie-cursor-*, while
// falling back to OpenUntouched when -shm is absent (closed app with
// uncheckpointed -wal).
func TestOpenLiveReadOnlyAvoidsTempCopies(t *testing.T) {
	cursorTempDir(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "pi.sqlite")
	wdb, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	wdb.SetMaxOpenConns(1)
	defer wdb.Close()
	for _, q := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA wal_autocheckpoint=0",
		"CREATE TABLE t (v TEXT)",
		"INSERT INTO t VALUES ('live-one')",
	} {
		if _, err := wdb.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(path + "-shm"); err != nil {
		t.Fatalf("expected live -shm: %v", err)
	}
	copiesBefore := cursorCopies.Load()
	inPlaceBefore := cursorInPlace.Load()
	for i := range 3 {
		if _, err := wdb.Exec("INSERT INTO t VALUES (?)", fmt.Sprintf("row-%d", i)); err != nil {
			t.Fatal(err)
		}
		rdb, closeDB, err := OpenLiveReadOnly(path)
		if err != nil {
			t.Fatal(err)
		}
		var n int
		if err := rdb.QueryRow("SELECT count(*) FROM t").Scan(&n); err != nil {
			closeDB()
			t.Fatal(err)
		}
		closeDB()
		if n != i+2 {
			t.Fatalf("round %d: count=%d, want %d", i, n, i+2)
		}
	}
	if got := cursorCopies.Load() - copiesBefore; got != 0 {
		t.Fatalf("live WAL+SHM store copied %d times, want 0", got)
	}
	if cursorInPlace.Load() == inPlaceBefore {
		t.Fatal("expected in-place read-only open")
	}
	if left := cursorTempCopies(t); len(left) > 0 {
		t.Fatalf("temp copies left behind: %v", left)
	}
}

// #10951: on Windows, transient antivirus/handle locks right after db.Close()
// caused os.RemoveAll to fail silently and leak magpie-cursor-* directories
// forever. Failed removals are queued and drained on retry and periodic sweep.
func TestCursorSnapFailedRemoveRetriedAndSwept(t *testing.T) {
	cursorTempDir(t)
	dir := filepath.Join(os.TempDir(), "magpie-cursor-locked-test")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "store.db"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cursorSnaps.Lock()
	oldHook, oldWait := cursorSnapRemoveHook, cursorSnapRetryWait
	cursorSnapRetryWait = 30 * time.Millisecond
	var attempts int
	var mu sync.Mutex
	cursorSnapRemoveHook = func(p string) error {
		mu.Lock()
		attempts++
		n := attempts
		mu.Unlock()
		if n <= 3 {
			return fmt.Errorf("simulated Windows sharing violation #%d", n)
		}
		return os.RemoveAll(p)
	}
	cursorSnaps.Unlock()
	t.Cleanup(func() {
		cursorSnaps.Lock()
		cursorSnapRemoveHook = oldHook
		cursorSnapRetryWait = oldWait
		delete(cursorSnaps.pending, dir)
		cursorSnaps.Unlock()
	})

	removeSnapDir(dir)
	deadline := time.Now().Add(3 * time.Second)
	for {
		cursorSnaps.Lock()
		done := len(cursorSnaps.pending) == 0 && !cursorSnaps.retrying
		cursorSnaps.Unlock()
		if _, err := os.Stat(dir); os.IsNotExist(err) && done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("queued snapshot dir %s was never removed after transient lock cleared", dir)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
