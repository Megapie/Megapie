//go:build !windows && !linux

package tray

// registerScheme: the Mac reads the scheme from the bundle's Info.plist.
func registerScheme() error { return nil }
