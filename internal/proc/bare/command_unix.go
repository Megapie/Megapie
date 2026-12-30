//go:build !windows

package bare

import "os/exec"

// Command is proc.Command on Unix, where a command has no window to hide
// and no batch script to wrap: exec's own.
func Command(name string, args ...string) *exec.Cmd {
	return exec.Command(name, args...)
}
