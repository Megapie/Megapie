//go:build !windows && !nogui

package tray

// Only Windows' tray draws a card's figure as its icon (traynumber.go).
func trayIconSize() int          { return 0 }
func trayNumberFontFile() []byte { return nil }
