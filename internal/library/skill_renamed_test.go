package library

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/appdir"
)

// The links agents have to the Library's skills, made while its folder was
// named magpie, are still the Library's once it is renamed: a sync leaves
// them as they are, and a skill taken out takes its link along.
func TestSkillLinksOutliveTheRename(t *testing.T) {
	h := sandbox(t)
	config := filepath.Join(h, "as-magpie")
	t.Setenv("XDG_CONFIG_HOME", config)
	if err := os.MkdirAll(filepath.Join(config, "magpie"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(h, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(h, "code/notes")
	skill(t, src, "notes", "Mine")
	link := filepath.Join(h, ".claude/skills/notes")
	os.MkdirAll(filepath.Dir(link), 0o755)
	if err := os.Symlink(src, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if _, err := ImportSkill("notes"); err != nil {
		t.Fatal(err)
	}
	before, err := os.Readlink(link)
	if err != nil || before != filepath.Join(config, "magpie/library/skills/notes") {
		t.Fatalf("%q, %v", before, err)
	}
	if err := appdir.Rename(nil); err != nil {
		t.Fatal(err)
	}
	if !ours(link, "notes") {
		t.Error("the link isn't taken for the Library's")
	}
	if _, err := Sync(); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.Readlink(link); after != before {
		t.Errorf("the link was changed to %s", after)
	}
	if _, err := RemoveSkill("notes"); err != nil {
		t.Fatal(err)
	}
	if to, _ := os.Readlink(link); to == before {
		t.Error("the link to a skill taken out stays")
	}
}
