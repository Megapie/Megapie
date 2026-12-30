package gui

import (
	"math"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/usage"
)

// beside it on the disk: a first All parsing 12k sessions kept that page a
// skeleton for 40 s. Only when the indexes on disk may be far behind
// (warm_stamp.go). Once per process.
//
// Not at start: a magpie started at login, by `magpie tray` or as `magpie
// web` with no page open read the history for nobody, ~0.6 s of CPU and a
// rebuilt Requests index after an update, and what the reads kept went
// two minutes later (statsIdle, requestIdle).
func warmSessions() {
	if testing.Testing() {
		return
	}
	warmOnce.Do(warmStart)
}

var warmOnce, steadyOnce sync.Once

// steadyGC is steadyGCStart, once a process and never in a test.
func steadyGC() {
	if testing.Testing() {
		return
	}
	steadyOnce.Do(steadyGCStart)
}

func warmsSessions(r *http.Request) bool {
	return r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/index.html")
}

func warmStart() {
	steadyGC()
	go warmHistory()
}

// warmAfter lets the window show its page before the history is read.
var warmAfter = 3 * time.Second

// holdRecounts is usage.HoldRecounts, watched by the warm-up's test.
var holdRecounts = usage.HoldRecounts

// warmHistory is the warm-up, when the indexes may be far behind
// (warmDue). When they aren't, a page's first ask reads what it needs of
// them, with no turn to wait for, as it does once a page has rested.
func warmHistory() {
	if !warmDue(time.Now()) {
		coldTurns.over.Store(true)
		return
	}
	// a new catalog's days are counted again after this, not beside it
	defer holdRecounts()()
	time.Sleep(warmAfter)
	// with few readers, as nobody waits on it yet: after an update
	// that reads every file again, it held every core (#1665)
	sessions.Warm(func() { warmUp(append(warmSteps(), letWarmGo)...) })
	stampWarm()
}

func warmSteps() []func() {
	var steps []func()
	if pageShown("usage") {
		steps = append(steps, func() { underTightGC(func() { usage.QueryPage(usage.All, usage.Filter{}, 0, 50) }) })
	}
	return steps
}

// pageShown is whether the built-in plugin id is on, so the window shows
// its page: before the runtime's first Refresh, every one is. A var for
// tests.
var pageShown = func(id string) bool {
	rt := pluginrt.Running()
	return rt == nil || rt.Active(id)
}

// warmUp runs the warm-up's reads, then hands what they threw away back to
// the system at once. Reading a long history allocates many times what it
// keeps (a 13k-session Codex and Claude Code history: ~830 MB allocated to
// keep ~80 MB of indexes), and Go's scavenger returns those pages only over
// the next minutes: a magpie that had just started read ~470 MB for its
// first two minutes at rest.
func warmUp(steps ...func()) {
	// each file read looked at once a second, not for each session or row
	// that asks: an empty sandbox's warm-up looked at settings.json ~300
	// times on Windows (#1665); a write still reads the disk (edit.Read)
	defer filememo.Hold()()
	defer coldTurns.over.Store(true)
	for _, step := range steps {
		func() {
			coldTurns.turn <- struct{}{}
			defer coldTurnDone()
			step()
		}()
	}
	debug.FreeOSMemory()
}

// coldTurns has the warm-up's reads and the pages' first asks take turns
// until the warm-up is over. A first start's window asks the Sessions
// page's stats and the Usage page's requests and heatmap while the
// warm-up reads the same history, each a first read of it held beside the
// others: ~150 MB of the asks' and ~40 MB of the warm-up's at once, a
// ~300 MB live heap and a 420–480 MB footprint (#2278). Each reads after
// the one before it has kept what it read, and most then find it kept.
var coldTurns = struct {
	turn chan struct{}
	over atomic.Bool
}{turn: make(chan struct{}, 1)}

// coldTurnDone ends a turn. What the request matching kept for a next
// read goes with it: kept for scratchLinger, it sat under the next
// turn's read of the history.
func coldTurnDone() {
	usage.ReleaseMatchScratch()
	<-coldTurns.turn
}

// coldTurnMost is how long a page waits for its turn: a warm-up stuck on
// one read never keeps the pages from answering.
const coldTurnMost = 2 * time.Minute

// coldTurnsTaken is false in tests, whose pages and warm-ups are their own.
var coldTurnsTaken = !testing.Testing()

// coldTurn is h taking its turn while the warm-up isn't over; the
// warm-up's reading goes at full speed while it waits (held's
// sessions.Ask).
func coldTurn(h http.HandlerFunc) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/usage":
			historyAsked.Or(askedUsage)
		default:
			historyAsked.Or(askedRequests)
		}
		if coldTurnsTaken && !coldTurns.over.Load() {
			t := time.NewTimer(coldTurnMost)
			select {
			case coldTurns.turn <- struct{}{}:
				defer coldTurnDone()
			case <-t.C:
			case <-r.Context().Done():
				// the reader went while it waited: nothing to read for it
				t.Stop()
				return
			}
			t.Stop()
		}
		// a range picked while this one waited stops its reads (the page's
		// rangeSignal): a turn that came as the reader went, the two ready
		// at once, isn't spent reading for nobody
		if r.Context().Err() != nil {
			return
		}
		h(rw, r)
	}
}

// underTightGC runs fn letting the heap grow by a tenth of what it holds,
// or by tightGCRoom when that is more (tightPercent), before a
// collection, not Go's default of all of it, and then puts back
// what was set; a GOGC the user set lower, or off, is kept. The usage
// page's read of the whole history holds every row of it at once (~270 MB
// live for 390k calls), and a cold start that rests at ~200 MB peaked at
// 555–587 MB in Activity Monitor there; under a quarter, 410–438 MB. That read
// and Codex's effort, which reads the whole ledger again while the page
// still holds its rows, run under it: the warm-up as a whole did too for
// ~11 s more CPU.
//
// It sets no memory limit. It held the memory Go asked of the system to
// what it held when fn began, and a cold start then reached the limit
// with the heap all live: from ~11 s to ~24 s it collected every ~160 ms,
// a core's worth, 3:39 of CPU in its first 60 s for 390k calls and 1166
// collections. Without it, 2:03–2:06 and 618, and the footprint's peak
// the same, 835–863 MB against 855 (#2278).
func underTightGC(fn func()) {
	defer tightenGC()()
	fn()
}

// tightGC is what the reads under a tight GC hold: the first to begin sets
// it, and the last to end puts back what was set before it. Each read
// putting back what it found let two at once leave GOGC tight for good,
// when the first to begin ended before the second.
var tightGC struct {
	sync.Mutex
	n      int  // reads under it
	was    int  // GOGC before the first
	hooked bool // a retightenGC is waiting for the next collection
	steady bool // steadyGCStart has run: retightenGC sets steadyPercent between reads
}

// tightenGC begins a read under a tight GC; undo ends it.
//
// It leaves GOMAXPROCS alone: that is the whole process's, the gateway's
// too. Four of them for as long as a page read, /api/usage/quotas waiting
// on vendors among them, are as many as the local masking model fills
// (guard.Cores), and each file a request looked at then waited its turn
// behind the model (#11204).
func tightenGC() (undo func()) {
	tightGC.Lock()
	defer tightGC.Unlock()
	if tightGC.n == 0 {
		was := debug.SetGCPercent(tightGCPercent)
		if was < tightGCPercent {
			debug.SetGCPercent(was)
		}
		tightGC.was = was
		if tightGCRoom > 0 && !tightGC.hooked {
			tightGC.hooked = true
			afterNextGC(retightenGC)
		}
	}
	tightGC.n++
	return sync.OnceFunc(func() {
		tightGC.Lock()
		defer tightGC.Unlock()
		if tightGC.n--; tightGC.n == 0 {
			debug.SetGCPercent(tightGC.was)
		}
	})
}

// tightGCPercent is a tenth. Under a quarter, a first start's footprint
// peaked at 390–397 MB, and a start with its caches at 304–321 MB, on a
// live heap of ~280 MB and ~250 MB: each read, and the window's polls
// beside it, let the heap grow by ~70 MB first. Under a tenth, 350–352
// MB and 271–275 MB, for ~20% more CPU in the first start's minute and
// ~2 s a minute of polls asking ten answers every 5 s (#2278).
const tightGCPercent = 10

// tightGCRoom is the least a tight GC lets the heap grow by before a
// collection. A tenth of a small heap is a few MB: a first start's reads
// began on a ~50 MB heap and allocate ~400 MB a second, so it collected
// ~28 times a second, 2,205 times in its first 78 s, and the collections
// were 69–72 s of its ~4:10 of CPU (#2278). With this room a heap of
// over 320 MB is held to a tenth still; one below grows by 32 MB. 0 in
// tests, whose GOGC is read as tightGCPercent while a read is under it.
var tightGCRoom = func() int64 {
	if testing.Testing() {
		return 0
	}
	return 32 << 20
}()

// tightPercent is the GOGC a tight GC sets on a live heap of live bytes:
// tightGCPercent, or enough for tightGCRoom, never above was, what was
// set before (off stays off).
func tightPercent(live int64, was int) int {
	p := tightGCPercent
	if live > 0 && tightGCRoom > 0 {
		p = max(p, int(min(tightGCRoom*100/live, math.MaxInt32)))
	}
	if was < p {
		return was
	}
	return p
}

// retightenGC sets the GOGC for the heap the collection just left, while
// a read is under a tight GC, and waits for the next one.
func retightenGC() {
	tightGC.Lock()
	defer tightGC.Unlock()
	if tightGC.n == 0 && !tightGC.steady {
		tightGC.hooked = false
		return
	}
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(s)
	if s[0].Value.Kind() == metrics.KindUint64 {
		live := int64(s[0].Value.Uint64())
		if tightGC.n > 0 {
			debug.SetGCPercent(tightPercent(live, tightGC.was))
		} else {
			debug.SetGCPercent(steadyPercent(live))
		}
	}
	afterNextGC(retightenGC)
}

// steadyGCStart has the heap grow by a quarter of what it holds before a
// collection, or by steadyGCRoom when that is more, not Go's default of
// all of it, for the life of the process; a GOGC the user set is kept.
// A window resting on ~60 MB live polls /api/state, /api/drift and
// /api/providers, ~10 MB thrown away a round, so at the default its
// footprint peaked at 138 MB and under half at 107-108 MB. On a real
// account's history (~100 MB live) a quarter took the resting footprint
// from 171 to 146 MB and its peak from 200 to 166 MB, with 60 busy poll
// rounds at 5.14s of CPU against 5.12s. Reads under a tight GC still set
// their tenth while they run.
func steadyGCStart() {
	if os.Getenv("GOGC") != "" {
		return
	}
	tightGC.Lock()
	defer tightGC.Unlock()
	tightGC.steady = true
	if tightGC.n == 0 {
		debug.SetGCPercent(steadyPercent(0))
	}
	if !tightGC.hooked {
		tightGC.hooked = true
		afterNextGC(retightenGC)
	}
}

// steadyGCPercent is the quarter steadyGCStart lets the heap grow by.
const steadyGCPercent = 25

// steadyGCRoom is the least it grows by: a quarter of a small heap is a
// few MB, and a heap under 64 MB grows by 16 MB, never by more than Go's
// default.
const steadyGCRoom = 16 << 20

// steadyPercent is the GOGC steadyGCStart sets on a live heap of live
// bytes (0 before the first collection: steadyGCPercent).
func steadyPercent(live int64) int {
	p := steadyGCPercent
	if live > 0 {
		p = max(p, int(min(steadyGCRoom*100/live, 100)))
	}
	return p
}

// afterNextGC runs fn on the finalizer goroutine once the next collection
// has finished.
func afterNextGC(fn func()) {
	type tick struct{ _ *byte } // a pointer keeps it off the tiny allocator
	runtime.SetFinalizer(&tick{}, func(*tick) { go fn() })
}

// agentCommand is the shell line that starts a: its Launch where it has
// one (agy, Claude Science, Cursor Private Inference), else its own
// program, quoted; on Windows a PowerShell line; "" for one with no
// program here (a desktop app). Nothing of the page's goes into it.
func agentCommand(a *agent.Agent) string {
	launch := ""
	if a.Launch != nil {
		launch = a.Launch()
	}
	return agentLine(a, launch, runtime.GOOS)
}

// agentLine is agentCommand with a's Launch already asked, for goos.
func agentLine(a *agent.Agent, launch, goos string) string {
	if launch != "" {
		return launch
	}
	if dir, bin := a.ClaudeFolder(); dir != "" {
		home, _ := os.UserHomeDir()
		return claudeFolderLine(dir, bin, home, goos)
	}
	if bin := a.BinPath(); bin != "" {
		if goos == "windows" {
			return "& " + proc.PowerShellQuote(bin)
		}
		return proc.ShellQuote(bin)
	}
	return ""
}

// claudeFolderLine starts claude, bin, on the Claude Code config folder
// dir, as the user would type it in goos's terminal
// (sessions.ClaudeFolderLine, which resuming a session of such a folder
// shares).
func claudeFolderLine(dir, bin, home, goos string) string {
	return sessions.ClaudeFolderLine(dir, bin, home, goos)
}
