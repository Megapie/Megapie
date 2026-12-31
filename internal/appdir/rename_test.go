package appdir

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/testenv"
)

// renameHome is a home with a setup magpie made.
func renameHome(t *testing.T) (config, cache string) {
	t.Helper()
	h := t.TempDir()
	testenv.SetHome(t, h)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("LOCALAPPDATA", filepath.Join(h, "AppData", "Local"))
	config, cache = filepath.Join(h, ".config"), filepath.Join(h, ".cache")
	for _, d := range []string{config, cache} {
		if err := os.MkdirAll(filepath.Join(d, "magpie"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "magpie", "f"), []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return config, cache
}

// A setup from magpie stays where it is until the user asks.
func TestRenameOnlyWhenAsked(t *testing.T) {
	config, cache := renameHome(t)
	if err := errors.Join(RenamePending(nil), LinkOldNames()); err != nil {
		t.Fatal(err)
	}
	if Config() != filepath.Join(config, "magpie") || Cache() != filepath.Join(cache, "magpie") {
		t.Fatalf("moved unasked: %s, %s", Config(), Cache())
	}
	r := RenameDue()
	if r == nil || len(r.From) != 2 || r.Pending {
		t.Fatalf("offered %+v", r)
	}
	if err := AskRename(); err != nil {
		t.Fatal(err)
	}
	if !RenameDue().Pending || !RenameAsked() {
		t.Fatal("not asked for")
	}
	if err := RenamePending(nil); err != nil {
		t.Fatal(err)
	}
	if Config() != filepath.Join(config, "megapie") || Cache() != filepath.Join(cache, "megapie") {
		t.Fatalf("still in %s, %s", Config(), Cache())
	}
	for _, d := range []string{config, cache} {
		for _, n := range []string{"magpie", "megapie"} {
			if got := readThrough(t, filepath.Join(d, n, "f")); got != "mine" {
				t.Errorf("%s/%s has %q", d, n, got)
			}
		}
	}
	if RenameDue() != nil || RenameAsked() {
		t.Error("offered again")
	}
}

// A new setup has MegaPie's name, and the link a magpie plugin looks under.
func TestNewSetupHasTheLink(t *testing.T) {
	h := t.TempDir()
	testenv.SetHome(t, h)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	if err := LinkOldNames(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Config(), "f"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readThrough(t, filepath.Join(h, ".config", "magpie", "f")); got != "new" {
		t.Errorf("under MegaPie: %q", got)
	}
}

// A rename that can't be made says why and leaves the setup in use.
func TestRenameFailureIsKept(t *testing.T) {
	config, _ := renameHome(t)
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	if err := os.Chmod(config, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(config, 0o700) })
	if err := AskRename(); err != nil {
		t.Fatal(err)
	}
	if err := RenamePending(nil); err == nil {
		t.Skip("this system renames in a folder that can't be written")
	}
	if Config() != filepath.Join(config, "magpie") {
		t.Fatalf("in use: %s", Config())
	}
	if r := RenameDue(); r == nil || r.Error == "" || r.Pending {
		t.Errorf("said %+v", r)
	}
}

// magpieLogs gives the home of renameHome the log and the system's cache
// folder magpie made there, and is the folder each is in.
func magpieLogs(t *testing.T) (logs, cache string) {
	t.Helper()
	sys, err := systemCacheNamed()
	if err != nil {
		t.Fatal(err)
	}
	named := []string{logsNamed(runtime.GOOS), sys}
	for _, d := range named {
		at := strings.Replace(d, "megapie", "magpie", 1)
		if err := os.MkdirAll(at, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(at, "g"), []byte("log"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return named[0], named[1]
}

func checkRest(t *testing.T, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if !strings.Contains(d, "megapie") {
			t.Fatalf("%s isn't MegaPie's name", d)
		}
		for _, at := range []string{d, strings.Replace(d, "megapie", "magpie", 1)} {
			if got := readThrough(t, filepath.Join(at, "g")); got != "log" {
				t.Errorf("%s has %q", at, got)
			}
		}
	}
	if fi, err := os.Lstat(dirs[0]); err != nil || !fi.IsDir() {
		t.Errorf("the logs are a link: %v", err)
	}
}

// The log and the system's cache folder come along with the rest.
func TestRenameTakesLogsAndSystemCache(t *testing.T) {
	renameHome(t)
	logs, cache := magpieLogs(t)
	if strings.Contains(Logs(), "megapie") {
		t.Fatalf("the log MegaPie left isn't kept in use: %s", Logs())
	}
	if err := errors.Join(AskRename(), RenamePending(nil)); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(Logs(), logs) {
		t.Errorf("the log is in %s", Logs())
	}
	checkRest(t, logs, cache)
	if RenameDue() != nil {
		t.Error("offered again")
	}
}

// One who had the folders renamed before the log was among them asked for
// it already: the next start does the rest.
func TestAnEarlierRenameIsFinished(t *testing.T) {
	renameHome(t)
	if err := Rename(nil); err != nil {
		t.Fatal(err)
	}
	logs, cache := magpieLogs(t)
	if !RenameAsked() {
		t.Fatal("the rest isn't due")
	}
	if err := RenamePending(nil); err != nil {
		t.Fatal(err)
	}
	checkRest(t, logs, cache)
	if RenameAsked() {
		t.Error("due again")
	}
}
