package tray

import "testing"

func TestTrayDoubleClickOpensTheWindowOnWindowsOnly(t *testing.T) {
	for goos, want := range map[string]bool{"windows": true, "darwin": false, "linux": false} {
		if got := trayDoubleClicks(goos); got != want {
			t.Errorf("%s: double-click opens the window = %v, want %v", goos, got, want)
		}
	}
}
