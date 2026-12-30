package update

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const testPredecessorEnv = "MAGPIE_TEST_PREDECESSOR"

func init() {
	switch os.Getenv(testPredecessorEnv) {
	case "old":
		os.Stdout.WriteString("ready\n")
		io.Copy(io.Discard, os.Stdin) // the test lets it go
		os.Exit(0)
	case "stuck": // quits into a DLL detach that never returns
		runtime.LockOSThread()
		k := windows.NewLazySystemDLL("kernel32.dll")
		sleep := k.NewProc("Sleep")
		if sleep.Find() != nil {
			os.Exit(9)
		}
		// a fiber-local storage callback runs on ExitProcess's last thread:
		// Sleep(INFINITE)
		idx, _, _ := k.NewProc("FlsAlloc").Call(sleep.Addr())
		if idx == 0xFFFFFFFF {
			os.Exit(9)
		}
		if ok, _, _ := k.NewProc("FlsSetValue").Call(idx, 0xFFFFFFFF); ok == 0 {
			os.Exit(9)
		}
		os.Exit(0)
	}
}

func TestAwaitGoneWaitsForPredecessor(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	old := exec.Command(self, "-test.run=^$")
	old.Env = append(os.Environ(), testPredecessorEnv+"=old")
	in, err := old.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := old.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		old.Wait()
	})
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "ready\n" {
		t.Fatalf("old: %q", line)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(old.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	t.Setenv("MAGPIE_REPLACES", strconv.Itoa(old.Process.Pid))
	release := time.AfterFunc(300*time.Millisecond, func() { in.Close() })
	defer release.Stop()
	AwaitPredecessor()
	if state, err := windows.WaitForSingleObject(h, 0); err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatalf("restart continued before the old process ended: %d, %v", state, err)
	}
}

// The magpie before stuck in its exit, one thread left on the gateway's
// port, is ended rather than waited for until the
// new one goes on beside it and hangs (BESTLJP0412 on X, 0.1.4179 to
// 0.1.4193: "Not Responding" after an update's restart). Its stand-in quits
// into a fiber-local storage callback that sleeps forever, which
// ExitProcess runs on its last thread as it would a DLL's detach.
func TestAwaitGoneEndsAMagpieStuckInItsExit(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	old := exec.Command(self, "-test.run=^$")
	old.Env = append(os.Environ(), testPredecessorEnv+"=stuck")
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { old.Wait(); close(exited) }()
	t.Cleanup(func() {
		old.Process.Kill()
		<-exited
	})
	pid := uint32(old.Process.Pid)
	for deadline := time.Now().Add(10 * time.Second); threads(pid) != 1; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the old MegaPie never got stuck in its exit: %d threads", threads(pid))
		}
	}
	saved := predecessorMax
	predecessorMax = 20 * time.Second
	t.Cleanup(func() { predecessorMax = saved })
	t.Setenv("MAGPIE_REPLACES", strconv.Itoa(old.Process.Pid))
	start := time.Now()
	AwaitPredecessor()
	took := time.Since(start)
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatalf("the start went on after %s with the old MegaPie still stuck in its exit", took.Round(time.Millisecond))
	}
	if took >= predecessorMax {
		t.Fatalf("waited the whole %s for a MegaPie stuck in its exit", predecessorMax)
	}
}
