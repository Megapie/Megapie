//go:build !darwin

package legacy

// Agent: only a Mac has launch agents.
func Agent(string) string { return "" }

// AppLeft is the Mac's.
func AppLeft(string) []string { return nil }
