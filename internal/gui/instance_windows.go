package gui

// Windows hands no gateway over (handover.go): a restart there waits for
// it to be idle, and MyGo handles the single-instance lock.

func releaseInstance()      {}
func retakeInstance()       {}
func handoffAlive(int) bool { return false }
