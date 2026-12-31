package legacy

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFolder(t *testing.T) {
	d := t.TempDir()
	p, old := filepath.Join(d, "megapie"), filepath.Join(d, "magpie")
	if got := Folder(p); got != p {
		t.Errorf("a new setup is in %s", got)
	}
	write(t, filepath.Join(old, "providers.json"), "old")
	if got := Folder(p); got != old {
		t.Errorf("a setup from MegaPie is read from %s", got)
	}
	if err := Rename(p, os.Symlink); err != nil {
		t.Fatal(err)
	}
	if got := Folder(p); got != p {
		t.Errorf("renamed, it is read from %s", got)
	}
	for _, f := range []string{p, old} {
		if got := read(t, filepath.Join(f, "providers.json")); got != "old" {
			t.Errorf("%s has %q", f, got)
		}
	}
	// p is taken away: the link leads nowhere, and isn't a folder to use
	os.RemoveAll(p)
	if got, _ := look(p); got != p {
		t.Errorf("with only a dangling link it is %s", got)
	}
}

// Two setups, each with files, are nobody's to join.
func TestRenameLeavesTwoFolders(t *testing.T) {
	d := t.TempDir()
	p, old := filepath.Join(d, "megapie"), filepath.Join(d, "magpie")
	write(t, filepath.Join(old, "f"), "magpie")
	write(t, filepath.Join(p, "f"), "megapie")
	if InUse(p) {
		t.Error("the other folder is offered for renaming")
	}
	if got := Apart(p); got != old {
		t.Errorf("the folder beside it is %q, want %s", got, old)
	}
	if err := Rename(p, os.Symlink); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(old, "f")) != "magpie" || read(t, filepath.Join(p, "f")) != "megapie" {
		t.Error("a folder was changed")
	}
}

func TestRenameOverEmptyFolder(t *testing.T) {
	d := t.TempDir()
	p, old := filepath.Join(d, "megapie"), filepath.Join(d, "magpie")
	write(t, filepath.Join(old, "f"), "x")
	os.Mkdir(p, 0o755)
	if err := Rename(p, os.Symlink); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(p, "f")) != "x" {
		t.Error("the files didn't come along")
	}
}

func TestRenameWithoutLinkGoesBack(t *testing.T) {
	d := t.TempDir()
	p, old := filepath.Join(d, "megapie"), filepath.Join(d, "magpie")
	write(t, filepath.Join(old, "f"), "x")
	no := errors.New("no links here")
	if err := Rename(p, func(string, string) error { return no }); !errors.Is(err, no) {
		t.Fatalf("got %v", err)
	}
	if Folder(p) != old || read(t, filepath.Join(old, "f")) != "x" {
		t.Error("the setup isn't where it was")
	}
}

// A setup moved to another disk is a link itself: the link is renamed.
func TestRenameMovedFolder(t *testing.T) {
	d := t.TempDir()
	p, old, disk := filepath.Join(d, "megapie"), filepath.Join(d, "magpie"), filepath.Join(d, "disk", "config")
	write(t, filepath.Join(disk, "f"), "x")
	if err := os.Symlink(disk, old); err != nil {
		t.Skip(err)
	}
	if err := Rename(p, os.Symlink); err != nil {
		t.Fatal(err)
	}
	if to, _ := os.Readlink(p); to != disk {
		t.Errorf("%s leads to %q", p, to)
	}
	if read(t, filepath.Join(old, "f")) != "x" {
		t.Error("the old path lost the files")
	}
}

func TestCurrent(t *testing.T) {
	d := t.TempDir()
	p, old := filepath.Join(d, "megapie"), filepath.Join(d, "magpie")
	skill := filepath.Join(old, "library", "skills", "x")
	write(t, filepath.Join(skill, "SKILL.md"), "x")
	if got := Current(p, skill); got != skill {
		t.Errorf("before the rename: %s", got)
	}
	if err := Rename(p, os.Symlink); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		skill:           filepath.Join(p, "library", "skills", "x"),
		old:             p,
		old + "-backup": old + "-backup",
		p:               p,
		"":              "",
	} {
		if got := Current(p, in); got != want {
			t.Errorf("Current(%q) = %q, want %q", in, got, want)
		}
	}
}
