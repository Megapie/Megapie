//go:build !darwin

package gui

// RunningAlready is the Mac's; elsewhere MyGo hands a
// second launch over (singleInstance).
func RunningAlready(showMain bool, link string) bool { return false }
