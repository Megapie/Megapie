package proc

import (
	"bytes"
	"encoding/binary"
	"strings"

	"golang.org/x/sys/unix"
)

// argv is a process's command line, the program first; nil when it can't
// be read.
func argv(pid int) []string {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil
	}
	return procArgs(b)
}

// procArgs reads kern.procargs2: the argument count, the path the process
// was started from, NULs to fill up, then the arguments and after them the
// environment, each ended by a NUL.
func procArgs(b []byte) []string {
	if len(b) < 4 {
		return nil
	}
	n := int(binary.NativeEndian.Uint32(b))
	_, rest, _ := bytes.Cut(b[4:], []byte{0})
	args := strings.Split(string(bytes.TrimLeft(rest, "\x00")), "\x00")
	return args[:min(max(n, 0), len(args))]
}
