//go:build windows && !nogui

package tray

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

var getSystemMetrics = windows.NewLazySystemDLL("user32.dll").NewProc("GetSystemMetrics")

func trayIconSize() int {
	px, _, _ := getSystemMetrics.Call(49) // SM_CXSMICON, WinUser.h
	return int(px)
}

// trayNumberFontFile is Segoe UI Semibold, Windows' own UI face, or its
// bold; nil when neither can be read.
func trayNumberFontFile() []byte {
	dir := os.Getenv("WINDIR")
	if dir == "" {
		dir = `C:\Windows`
	}
	for _, n := range []string{"seguisb.ttf", "segoeuib.ttf"} {
		if b, err := os.ReadFile(filepath.Join(dir, "Fonts", n)); err == nil {
			return b
		}
	}
	return nil
}
