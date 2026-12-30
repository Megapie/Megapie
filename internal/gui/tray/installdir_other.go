//go:build !windows && !nogui

package tray

// askInstallFolder: only Windows installs a download itself.
func askInstallFolder() {}
