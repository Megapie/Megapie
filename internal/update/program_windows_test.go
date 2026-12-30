package update

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/testenv"
)

// drive is a folder every account of the computer may change what is made
// in, as the top of another drive is.
func drive(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "drive")
	if err := os.Mkdir(d, 0o755); err != nil {
		t.Fatal(err)
	}
	testenv.AsOnADrive(t, d)
	return d
}

func notOthers(t *testing.T, ps ...string) {
	t.Helper()
	for _, p := range ps {
		if testenv.OthersMayChange(t, p) {
			t.Errorf("every account may change %s", p)
		}
	}
}

// Installed in a folder on another drive, the program is the user's alone
// to change, or another account's could take its place and run as them.
func TestProgramInstalledOnAnotherDrive(t *testing.T) {
	f := newInstallFixture(t)
	dir := filepath.Join(drive(t), "magpie")
	to := filepath.Join(dir, "megapie.exe")
	f.ask(t, dir)
	if err := installFresh(f.exe, to); err != nil {
		t.Fatal(err)
	}
	notOthers(t, dir, to)

	// and the terminal's command, made there later
	com, err := writeCom([]byte("MZ launcher"), filepath.Dir(to), to)
	if err != nil {
		t.Fatal(err)
	}
	notOthers(t, com)
}

// The megapie.com a terminal runs is never one another account wrote, even
// with magpie's own bytes in it: it is that account's to change after.
func TestProgramComFromAnotherAccount(t *testing.T) {
	exe := filepath.Join(drive(t), "megapie.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := []byte("MZ launcher")
	com, err := writeCom(launcher, filepath.Dir(exe), exe)
	if err != nil {
		t.Fatal(err)
	}
	testenv.GiveToGuest(t, com)
	if appdir.TrustBeside(exe, com) {
		t.Fatal("the guest's megapie.com is trusted")
	}
	if _, err := writeCom(launcher, filepath.Dir(exe), exe); err != nil {
		t.Fatal(err)
	}
	if !appdir.TrustBeside(exe, com) {
		t.Error("another account's megapie.com was left in place")
	}
	notOthers(t, com)
}

// No installing in a folder of another account's, which can put anything
// there after.
func TestProgramNotInstalledInAnotherAccountsFolder(t *testing.T) {
	f := newInstallFixture(t)
	theirs := filepath.Join(drive(t), "theirs")
	if err := os.Mkdir(theirs, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(theirs, "magpie")
	if err := Installable(dir); err != nil {
		t.Fatal(err)
	}
	testenv.GiveToGuest(t, theirs)
	if err := Installable(dir); !errors.Is(err, appdir.ErrOthersFolder) {
		t.Errorf("the check says %v", err)
	}
	if err := installFresh(f.exe, filepath.Join(dir, "megapie.exe")); !errors.Is(err, appdir.ErrOthersFolder) {
		t.Errorf("installing says %v", err)
	}
	if exists(dir) {
		t.Error("the folder was made")
	}
}
