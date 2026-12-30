package agent

import (
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/desktopdir"
)

// With Claude MegaPie turned off, the user's own Claude, never on MegaPie,
// isn't offered a Restart; one still running in the mode MegaPie had put it
// in is.
func TestClaudeDesktopOffMagpieRestart(t *testing.T) {
	home := restartSandbox(t)
	old := desktopdir.OS
	desktopdir.OS = "darwin"
	t.Cleanup(func() { desktopdir.OS = old })
	usual, iso, on, _ := isolatedFakes(t, home)
	*on = true
	desktopWrite(t, usual.config, `{"mcpServers":{}}`)
	desktopWrite(t, usual.config3p, `{"deploymentMode":"1p"}`)
	apps := filepath.Join(home, "Applications")
	bundle := macApp(t, apps, "Claude.app", claudeDesktopApp.id, "Claude")
	restartOnMac = true
	appFolders = func() []string { return []string{apps} }
	dir := usual.dir
	running = func(pat string) (out []runningProc) {
		for _, cmd := range []string{
			bundle + "/Contents/MacOS/Claude",
			bundle + "/Contents/Frameworks/Claude Helper.app/Contents/MacOS/Claude Helper --type=gpu-process --user-data-dir=" + dir + " --lang=en",
		} {
			if regexp.MustCompile(pat).MatchString(cmd) {
				out = append(out, runningProc{time.Hour, cmd})
			}
		}
		return out
	}
	a := claudeDesktop(home)
	if err := a.Connect(); err != nil {
		t.Fatal(err)
	}
	a.AppBehind()
	if err := a.Disconnect(); err != nil {
		t.Fatal(err)
	}
	*on = false
	a = claudeDesktop(home)
	if got := a.AppBehind(); got != nil {
		t.Fatalf("a Restart for the user's own Claude, in %s not %s", dir, iso.dir3p)
	}
	dir = usual.dir3p
	if a.AppBehind() == nil {
		t.Fatal("no Restart for a Claude still in MegaPie's mode")
	}
}
