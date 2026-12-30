package gateway

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestDesktopNotificationIsNeverCode(t *testing.T) {
	const title, body = "x; Start-Process calc", `"; Start-Process notepad; <a href="file:///etc">`
	cmd, err := desktopNotifyCommand(t.Context(), "windows", title, body)
	if err != nil {
		t.Fatal(err)
	}
	if n := slices.Index(cmd.Args, "-Command"); n < 0 || n != len(cmd.Args)-2 {
		t.Errorf("the script isn't the last argument: %q", cmd.Args)
	}
	if all := strings.Join(cmd.Args, " "); strings.Contains(all, "calc") || strings.Contains(all, "notepad") {
		t.Errorf("the page's words are in PowerShell's script: %q", cmd.Args)
	}
	for _, want := range []string{notifyTitleEnv + "=" + title, notifyBodyEnv + "=" + body} {
		if !slices.Contains(cmd.Env, want) {
			t.Errorf("no %q in the command's environment", want)
		}
	}

	cmd, err = desktopNotifyCommand(t.Context(), "darwin", title, body)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"--", title, body}; !slices.Equal(cmd.Args[3:], want) || strings.Contains(cmd.Args[2], "calc") {
		t.Errorf("osascript is given %q", cmd.Args)
	}

	if got := notifyText("  a\x00b\u4f60 ", 4); got != "ab" {
		t.Errorf("a cut notification says %q", got)
	}
}

// The real PowerShell shows a balloon whose words would have run as code.
func TestDesktopNotificationRunsNothingOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("PowerShell's own reading of its arguments")
	}
	dir := t.TempDir()
	made := filepath.Join(dir, "made")
	cmd, err := desktopNotifyCommand(t.Context(), "windows", "x; New-Item -ItemType File -Path '"+made+"'", "$(New-Item -ItemType File -Path '"+made+"')")
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	t.Logf("powershell: %v %s", err, out)
	if _, err := os.Stat(made); err == nil {
		t.Fatal("PowerShell ran the notification's words")
	}
}
