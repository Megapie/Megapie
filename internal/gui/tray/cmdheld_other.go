//go:build !darwin && !nogui

package tray

// cmdClick: only the Mac drags its tray icons with a modifier.
func cmdClick() bool { return false }
