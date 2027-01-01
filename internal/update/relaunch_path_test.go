package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A Mac app restarts from whatever folder it is in: one whose name has a $
// or a backtick is opened again under that name, not what a shell makes of it.
func TestRelaunchFromAFolderWithADollar(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh")
	}
	dir := t.TempDir()
	opened := filepath.Join(dir, "opened")
	// as the Mac's open: fails for an app that isn't there
	stub := "#!/bin/sh\nfor a; do case $a in *.app) [ -d \"$a\" ] || { echo \"The file $a does not exist.\" >&2; exit 1; }; echo \"$a\" >> '" + opened + "'; esac; done\n"
	if err := os.WriteFile(filepath.Join(dir, "open"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"Mine $HOME", "a`b`", `it's "ours" \ 中文`} {
		bundle := filepath.Join(dir, folder, "MegaPie.app")
		if err := os.MkdirAll(filepath.Join(bundle, "Contents", "MacOS"), 0o755); err != nil {
			t.Fatal(err)
		}
		log := filepath.Join(dir, "log")
		os.Remove(opened)
		os.Remove(log)
		cmd := exec.Command("/bin/sh", "-c", relaunchScript(bundle, true, false, log, nil))
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
		cmd.Run()
		if b, _ := os.ReadFile(opened); strings.TrimSpace(string(b)) != bundle {
			said, _ := os.ReadFile(log)
			t.Errorf("%s wasn't opened again, but %q:\n%s", bundle, strings.TrimSpace(string(b)), said)
		}
	}
}
