package cli

import (
	"context"
	"log"
	"os"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/update"
)

// A service manager can keep the old executable running after a local
// replacement. Wait for idle before switching to the installed binary.

// serveFollowTick is how often serve looks at its program on disk;
// serveIdleSettle is how long nothing has ended before it counts as idle
// (the gap of a tool chain, as gui's idleSettle); serveWaitMost is how
// long it waits for that before it restarts once nothing is in flight,
// however recent. Vars for the tests.
var (
	serveFollowTick = 5 * time.Second
	serveIdleSettle = 10 * time.Second
	serveWaitMost   = time.Hour
)

// serveRestart runs the new program in serve's place; a var for the tests.
var serveRestart = update.Restart

// serveFollow watches exe, the program serve started from (started is its
// os.Stat then), and calls stop once it has been replaced and busy says
// the gateway is idle. Restart reports the program to run in this one's
// place once stop has been called for it, "" otherwise.
type serveFollow struct {
	exe      string
	started  os.FileInfo
	busy     func() gateway.Busy
	released bool
	stop     func()

	mu      sync.Mutex
	due     time.Time // when the replaced program was first seen
	stopped bool
}

// program is the program this process runs, as it was on disk when looked
// at.
type program struct {
	exe  string
	then os.FileInfo
}

// serveProgram is this process's program now; nil when it can't be told
// (no path, or no file there). A var for the tests.
var serveProgram = func() *program {
	exe, err := update.Executable()
	if err != nil {
		return nil
	}
	st, err := os.Stat(exe)
	if err != nil {
		return nil
	}
	return &program{exe, st}
}

// updatedWaiting is asked once a serve that waited for the gateway's port
// (awaitGatewayFree) may have it, with p looked at before the wait: an
// update put in during it, days as a rule beside the app, is run in this
// one's place now, before anything is served. serveFollow looks at the
// program only as it starts to serve and took the new one for its own: the
// old version served on. True when the new version was started beside this
// one, which then ends (Windows); when it can't be run, this one serves.
func (p *program) updatedWaiting() bool {
	if p == nil || !update.Released(version) || !update.Replaced(p.exe, p.then) {
		return false
	}
	log.Printf("megapie serve: %s was updated while this one waited; restarting into it", p.exe)
	if err := serveRestart(p.exe, os.Args[1:], os.Environ(), func() {}); err != nil {
		log.Printf("megapie serve: %v; %s serves", err, version)
		return false
	}
	return true
}

// newServeFollow follows the program this process runs, for s; nil when
// it can't be told.
func newServeFollow(s *gateway.Server, stop func()) *serveFollow {
	p := serveProgram()
	if p == nil {
		return nil
	}
	return &serveFollow{exe: p.exe, started: p.then, busy: s.Busy, released: update.Released(version), stop: stop}
}

// run looks every serveFollowTick until ctx ends or serve is stopped.
func (f *serveFollow) run(ctx context.Context) {
	if f == nil || !f.released {
		return
	}
	t := time.NewTicker(serveFollowTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if f.check(time.Now()) {
			return
		}
	}
}

// check stops serve when the program was replaced and the gateway is idle
// at now; it reports whether it did.
func (f *serveFollow) check(now time.Time) bool {
	if !update.Replaced(f.exe, f.started) {
		return false
	}
	f.mu.Lock()
	if f.due.IsZero() {
		f.due = now
		log.Printf("megapie serve: %s was updated; restarting into it once the gateway is idle", f.exe)
	}
	waited := now.Sub(f.due)
	f.mu.Unlock()
	b := f.busy()
	if b.Any() || now.Sub(b.Last) < serveIdleSettle && waited < serveWaitMost {
		return false
	}
	f.mu.Lock()
	f.stopped = true
	f.mu.Unlock()
	f.stop()
	return true
}

// restartTo is the program to run in serve's place, "" when serve wasn't
// stopped for an update.
func (f *serveFollow) restartTo() string {
	if f == nil {
		return ""
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.stopped {
		return ""
	}
	return f.exe
}
