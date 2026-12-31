package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/settings"
)

// magpie's own files written while a sync's filter is on, with ~/.config a
// link into another folder (a dotfiles repo; ylorn on Discord): a change to
// the tray cards is saved under the settings lock, the filter leaves it alone,
// and nothing waits on the lock its own writer holds. The GUI hung for
// good ~10s after every start, with SIGTERM ignored.
func TestOwnWritesDuringASyncWithALinkedConfig(t *testing.T) {
	home := syncHome(t)
	t.Setenv("MAGPIE_ADDR", "")
	cfg := filepath.Join(home, ".config")
	if err := os.RemoveAll(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), cfg); err != nil {
		t.Skip(err)
	}
	s := settings.Load()
	s.Port = 3593
	// an address on another machine and keys in settings.json: what the
	// filter would weigh, with the LAN key, were it not magpie's own
	s.PluginProxy = "http://proxy.example:8080"
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	want := []string{"codex", "claude"}
	within(t, "settings.Save", func() error {
		return synced(&Agent{Path: settings.Path(), Sync: func() error {
			s := settings.Load()
			s.TrayUsages = slices.Clone(want)
			return settings.Save(s)
		}})
	})
	if got := settings.Load(); !slices.Equal(got.TrayUsages, want) || got.PluginProxy != "http://proxy.example:8080" {
		t.Errorf("settings as written: tray cards %v, plugin proxy %q", got.TrayUsages, got.PluginProxy)
	}
}

// within runs fn and fails the run when it hasn't returned in 10s: a
// goroutine stuck on a lock it holds can't be ended, so the binary is.
func within(t *testing.T, what string, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(10 * time.Second):
		// not a panic: its cleanups would wait on the lock too
		buf := make([]byte, 1<<20)
		buf = buf[:runtime.Stack(buf, true)]
		fmt.Fprintf(os.Stderr, "--- FAIL: %s: %s deadlocked under a sync's filter:\n%s\n", t.Name(), what, buf)
		os.Exit(1)
	}
}
