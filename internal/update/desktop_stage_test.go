package update

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNoCompanionPutBackOnTheDesktop(t *testing.T) {
	desktop := t.TempDir()
	exe := filepath.Join(desktop, "megapie.exe")
	if err := os.WriteFile(exe, []byte("MZ this version"), 0755); err != nil {
		t.Fatal(err)
	}
	was, wasDL, wasTo := comLauncher, downloadFolder, installTarget
	t.Cleanup(func() { comLauncher, downloadFolder, installTarget = was, wasDL, wasTo })
	comLauncher = []byte("MZ launcher")
	downloadFolder = func(dir string) bool { return samePath(dir, desktop) }
	installTarget = func() string { return "" } // runs where it is (portable, MAGPIE_NO_INSTALL)
	t.Setenv("PATH", desktop)
	com := filepath.Join(desktop, comName)
	if err := EnsureCompanion(exe); err != nil || exists(com) {
		t.Fatalf("megapie.com written on the Desktop: %v", err)
	}
	if _, err := writeCom([]byte("MZ older launcher"), filepath.Dir(exe), exe); err != nil {
		t.Fatal(err)
	}
	if err := EnsureCompanion(exe); err != nil || !comRuns(com, exe) {
		t.Fatalf("megapie.com there not kept: %v", err)
	}
	if b, _ := os.ReadFile(com); string(b) != string(comText(comLauncher, desktop, exe)) {
		t.Fatal("megapie.com there not brought up to date")
	}
	os.Remove(com)
	if err := EnsureCompanion(exe); err != nil || exists(com) {
		t.Fatalf("a deleted megapie.com came back: %v", err)
	}
	// a folder of the user's own on PATH is as before
	other := filepath.Join(t.TempDir(), "megapie.exe")
	t.Setenv("PATH", filepath.Dir(other))
	if err := EnsureCompanion(other); err != nil || !exists(filepath.Join(filepath.Dir(other), comName)) {
		t.Fatalf("megapie.com not written in a folder of the user's on PATH: %v", err)
	}
}
