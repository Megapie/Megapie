//go:build !darwin || !cgo

package tray

// dockFlap: only macOS has a Dock tile to flap.
func dockFlap() {}
