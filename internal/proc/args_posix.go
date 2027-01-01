//go:build !windows && !darwin

package proc

import (
	"os"
	"strconv"
	"strings"
)

// argv is a process's command line, the program first; nil when it can't
// be read.
func argv(pid int) []string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
}
