package update

import (
	"fmt"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	// predecessorMax is how long the magpie before may take to quit: its
	// OnShutdown ports Codex's rollouts, puts agents' configs back and
	// may install an update, and a sign-in a plugin is renewing is let be
	// saved after it (plugin.StopRenewing)
	predecessorMax = 80 * time.Second
	// stuckFor is how long the magpie before may sit with one thread left
	// before it is taken for stuck in its exit and ended (stuckExiting)
	stuckFor = time.Second
)

func awaitGone(pid int) {
	start := time.Now()
	self, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		self, err = windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	}
	if err != nil {
		return // gone already
	}
	defer windows.CloseHandle(self)
	if !awaitExit(self, uint32(pid), predecessorMax) {
		logPredecessor("the MegaPie before (%d) is still running after %s; going on", pid, predecessorMax)
		return
	}
	if time.Since(start) > time.Second {
		logPredecessor("waited %s for the MegaPie before (%d) to end", time.Since(start).Round(100*time.Millisecond), pid)
	}
}

// awaitExit waits up to limit for the magpie before (h, pid) to end. One
// that sits with a single thread left is stuck in its exit: ExitProcess
// has ended every other thread and a DLL's detach on the last one waits
// for one of them, forever, while the process still holds the gateway's
// port (BESTLJP0412
// on X: after an update's restart the window was "Not Responding" and the
// old magpie sat there with one thread). Nothing of it is left to finish,
// so it is ended.
func awaitExit(h windows.Handle, pid uint32, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	var oneSince time.Time
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return false
		}
		if waitHandle(h, min(left, 250*time.Millisecond)) {
			return true
		}
		if !stuckExiting(pid) {
			oneSince = time.Time{}
			continue
		}
		if oneSince.IsZero() {
			oneSince = time.Now()
			continue
		}
		if time.Since(oneSince) < stuckFor {
			continue
		}
		logPredecessor("the MegaPie before (%d) is stuck in its exit with one thread left; ending it", pid)
		if err := windows.TerminateProcess(h, 1); err != nil {
			logPredecessor("ending the MegaPie before (%d): %v", pid, err)
			oneSince = time.Time{}
			continue
		}
		return waitHandle(h, max(time.Until(deadline), 5*time.Second))
	}
}

// stuckExiting says whether pid has a single thread left: a Go program
// running has several (the scheduler's monitor at least), so one left is
// ExitProcess under way.
func stuckExiting(pid uint32) bool { return threads(pid) == 1 }

// threads is how many threads pid has, 0 when it isn't found.
func threads(pid uint32) uint32 {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if e.ProcessID == pid {
			return e.Threads
		}
	}
	return 0
}

func logPredecessor(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "MegaPie: "+format+"\n", a...)
}

// waitHandle waits up to max for the process h to end.
func waitHandle(h windows.Handle, max time.Duration) bool {
	ms := uint32(0)
	if max > 0 {
		ms = uint32(max / time.Millisecond)
	}
	ev, err := windows.WaitForSingleObject(h, ms)
	return err == nil && ev == windows.WAIT_OBJECT_0
}
