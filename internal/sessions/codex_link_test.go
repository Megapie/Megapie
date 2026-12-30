package sessions

import (
	"os"
	"os/exec"
	"path/filepath"

	"runtime"
	"strings"
	"testing"
)

// linkFolder makes path a link to the folder target: on Windows a junction,
// which is what the Codex CLI itself makes of ~/.codex/sessions when .codex
// is kept on another drive, and a symlink elsewhere.
func linkFolder(t *testing.T, target, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput(); err != nil {
			t.Skipf("mklink /J: %v %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlink: %v", err)
	}
}

// The same holds for the other agents whose sessions are walked from one
// root: WorkBuddy's (and CodeBuddy Code's) projects folder, each session
// named under the agent's own folder.
func TestBuddyProjectsBehindALink(t *testing.T) {
	setupAgents(t)
	before := workbuddyFiles()
	if len(before) == 0 {
		t.Fatal("the fixture has no WorkBuddy session")
	}
	live := filepath.Join(WorkBuddyDir(), "projects")
	elsewhere := filepath.Join(t.TempDir(), "projects")
	if err := os.Rename(live, elsewhere); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, elsewhere, live)
	after := workbuddyFiles()
	if len(after) != len(before) {
		t.Fatalf("WorkBuddy sessions behind a link: %d, want %d", len(after), len(before))
	}
	for _, f := range after {
		if !strings.HasPrefix(f.path, live+string(filepath.Separator)) {
			t.Fatalf("a WorkBuddy session behind a link is named %s, want it under %s", f.path, live)
		}
	}
}
