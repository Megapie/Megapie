package gui

import (
	"net/http"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/update"
)

// PrepareDesktop runs the standalone development backend when requested.
// The shell keeps its panel open across a backend rebuild.
func PrepareDesktop(version string) (bool, error) {
	Version = version
	if devRole() != "backend" {
		return false, nil
	}
	startBackend()
	return true, devBackend()
}

func TakeOverDesktop() int {
	startExe, _ = update.Executable()
	handoverHost.Store(true)
	EnableGatewayPause() // the gateway paused from its menu (gatewaypause.go)
	before := 0
	if startExe != "" {
		before = takeOver(startExe)
		if before != 0 && runtime.GOOS == "linux" {
			// Acknowledge the inherited socket before waiting for the old tray's lock.
			startBackend()
			awaitExit(before, handedOffWait)
		}
	}
	return before
}

func ClearPrevious(pid int) { clearOnceGone(pid, bundleOf()) }
func HandedOver() bool      { return handedOver.Load() }

type Desktop struct {
	Tab   http.Handler
	owner Windows
}

func StartDesktop(h Windows) Desktop {
	if d := devDesktop(h); d != nil {
		return *d
	}
	startBackend()
	return Desktop{Tab: Handler(desktopTab{h}, nil), owner: h}
}

func (d Desktop) StartBrowser() (func(string) (string, error), error) {
	if err := appPageServer.start(d.Tab, d.owner); err != nil {
		return nil, err
	}
	if d.owner != nil {
		go rewireAgentsOnStart()
	}
	return appPageServer.link, nil
}

func ShutdownDesktop() {
	StopServing()
	proc.EndProbes()
	if handedOver.Load() {
		return
	}
	finishAgentRoutesOnQuit()
	saveSessionsOnQuit()
}

func RestartDesktop(quit func()) {
	if restartSelfNow(false, false, "") {
		leave(quit)
	}
}

func ImportView(link string) string {
	now := time.Now()
	if v, ok := libView(link, now); ok {
		return v
	}
	if v, ok := pluginView(link, now); ok {
		return v
	}
	return "providers&import=" + stash(link)
}

// TrayEvents routes settings changes and lifecycle events to the one
// native tray. A standalone web process has no observer.
type TrayEvents struct {
	Menu, Fonts, Activity, Usage, HandedOver func()
}

var observer atomic.Pointer[TrayEvents]

func ObserveTray(events TrayEvents) func() {
	previous := observer.Swap(&events)
	return func() { observer.CompareAndSwap(&events, previous) }
}

func trayEvents() TrayEvents {
	if e := observer.Load(); e != nil {
		return *e
	}
	return TrayEvents{}
}
