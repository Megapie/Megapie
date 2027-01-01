//go:build !windows

package gui

import (
	"os/exec"
	"testing"
	"time"
)

// After a restart on Linux the tray icon and the page wait for the MegaPie
// before to end. One that has ended, whose starter (a session script that
// went on to exec its window manager) never collects it, isn't waited for.
func TestAwaitExitOfOneNeverCollected(t *testing.T) {
	old := exec.Command("/usr/bin/true")
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	defer old.Wait()
	at := time.Now()
	awaitExit(old.Process.Pid, 5*time.Second)
	if d := time.Since(at); d > 3*time.Second {
		t.Errorf("waited %v for one that had ended", d.Round(time.Millisecond))
	}
	running := exec.Command("/bin/sleep", "60")
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { running.Process.Kill(); running.Wait() }()
	if !handoffAlive(running.Process.Pid) {
		t.Error("one that runs was taken for ended")
	}
}
