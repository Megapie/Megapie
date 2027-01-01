package gateway

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Active is one agent request in flight, as /v1/magpie/concurrency lists
// it for a status bar's hover (#2132, bigbitbox): which agent asked, for
// which model, since when, and where it stands. It holds no prompt, reply
// or key. Model is as asked. Provider is the selected member. Phase is
// "queue" before a turn, "slot" in a key or account queue, "rpm" while it
// waits for room in the minute (MaxRPM), "upstream" while a try is out at
// the vendor. A request served another way (a subscription bridge,
// a title helper) has none.
type Active struct {
	ID       int64     `json:"id"`
	Agent    string    `json:"agent"`
	Model    string    `json:"model,omitempty"`
	Provider string    `json:"provider,omitempty"`
	Session  string    `json:"session,omitempty"`
	Started  time.Time `json:"started"`
	Millis   int64     `json:"ms"`
	Phase    string    `json:"phase,omitempty"`
	Route    int64     `json:"route,omitempty"` // its routing trace's id
}

const (
	phaseSlot     = "slot"
	phaseRPM      = "rpm"
	phaseUpstream = "upstream"
)

// Waiting reports whether the request is queued for a turn, slot or rate limit.
func (a Active) Waiting() bool {
	return a.Phase == phaseQueue || a.Phase == phaseSlot || a.Phase == phaseRPM
}

// Activity adds the target and live counters for the local activity snapshot.
// The public concurrency endpoint never includes a caller's key metadata.
type Activity struct {
	Active
	TargetModel              string
	CallerKey, CallerKeyName string
	TTFT, LiveMs             int64
	EstTok                   int
}

// inflight is a request counted for Busy, kept on its context so routing
// can tell it its route and its phase.
type inflight struct {
	cancel  context.CancelCauseFunc
	id      int64
	agent   string
	codex   bool
	session string
	start   time.Time
	route   atomic.Pointer[Route]
	phase   atomic.Value // string
	// begun: every route begun for it, the first its own, for endBroken
	mu    sync.Mutex
	begun []*Route
	// unrouted: its watch while no route is begun for it (unrouted.go)
	unrouted *unroutedHold
	// tr: the trace its routes are in, for the phase they say (under mu)
	tr *trace
	// curves: the speed meter its reply is counted in (under mu)
	curves *curveMeter
	// live: its reply counted as it reaches the agent (live.go)
	live atomic.Pointer[liveRow]
}

type inflightKey struct{}

// inflights are the requests counted for Busy, by id.
type inflights struct {
	mu  sync.Mutex
	seq int64
	m   map[int64]*inflight
	// ended: the reply tokens of those that ended, estimated as Output
	// reads them, added as each leaves m (under mu, so a read sees a
	// reply's tokens once, in flight or ended)
	ended int64
	// closed when the last handler leaves after a forced shutdown
	drained chan struct{}
}

// add counts r in and answers it with its inflight on its context, and the
// func that counts it out. Both are nil after a forced shutdown.
func (l *inflights) add(r *http.Request) (*http.Request, func()) {
	agent := callerFrom(r).agent
	ctx, cancel := context.WithCancelCause(r.Context())
	f := &inflight{cancel: cancel, agent: agent, codex: agent == "codex" || fromCodex(r.Header), session: sessionOf(r.Header), start: time.Now()}
	l.mu.Lock()
	if l.drained != nil {
		l.mu.Unlock()
		cancel(nil)
		return nil, nil
	}
	if l.m == nil {
		l.m = map[int64]*inflight{}
	}
	l.seq++
	f.id = l.seq
	l.m[f.id] = f
	l.mu.Unlock()
	return r.WithContext(context.WithValue(ctx, inflightKey{}, f)), func() {
		cancel(nil)
		tok := f.live.Load().tokens()
		l.mu.Lock()
		delete(l.m, f.id)
		f.cancel = nil
		l.ended += tok
		if l.drained != nil && len(l.m) == 0 {
			close(l.drained)
		}
		l.mu.Unlock()
	}
}

// cut cancels requests before their connections are closed, so the
// ledger can distinguish shutdown from an agent leaving.
func (l *inflights) cut() {
	l.mu.Lock()
	if l.drained == nil {
		l.drained = make(chan struct{})
		if len(l.m) == 0 {
			close(l.drained)
		}
	}
	pending := make([]context.CancelCauseFunc, 0, len(l.m))
	for _, f := range l.m {
		pending = append(pending, f.cancel)
	}
	l.mu.Unlock()
	for _, cancel := range pending {
		cancel(errGatewayShutdown)
	}
}

func (l *inflights) waitForCut() {
	l.mu.Lock()
	drained := l.drained
	l.mu.Unlock()
	if drained == nil {
		return
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-drained:
	case <-timer.C:
		log.Print("gateway: timed out waiting for interrupted requests to finish recording usage")
	}
}

// inflightOf is ctx's request in flight, nil when it isn't counted.
func inflightOf(ctx context.Context) *inflight {
	f, _ := ctx.Value(inflightKey{}).(*inflight)
	return f
}

// notePhase says where ctx's request in flight stands now, and answers the
// func that puts back where it stood before: a try out at the vendor whose
// own requests wait for room in the minute (rpmTransport) is out at the
// vendor again once they go.
//
// A phase is a wait magpie knows of (noteWait): one before a route is
// begun has unroutedMost, not unroutedUnknown.
func notePhase(ctx context.Context, phase string) (restore func()) {
	f := inflightOf(ctx)
	if f == nil {
		return func() {}
	}
	was, _ := f.phase.Load().(string)
	f.phase.Store(phase)
	waited := noteWait(ctx, phase)
	return func() { waited(); f.phase.Store(was) }
}

// noteRoute ties ctx's request in flight to its routing trace, the first
// route begun for it: the one for what the agent asked.
func noteRoute(ctx context.Context, rt *Route) {
	if f := inflightOf(ctx); f != nil {
		f.route.CompareAndSwap(nil, rt)
		f.mu.Lock()
		f.begun = append(f.begun, rt)
		var shown *Route
		if f.unrouted != nil {
			shown = f.unrouted.routed()
		}
		f.mu.Unlock()
		if shown != nil {
			// the route that showed it while it waited gives way to its own
			f.unrouted.s.trace.drop(shown)
		}
	}
}

// panicEnded is what a route ended by endBroken says.
const panicEnded = "MegaPie broke off this request: an internal error (in MegaPie's log)"

// endBroken ends every route begun for f that its handler left in flight
// when it panicked, and each of their tries still out: net/http recovers
// the panic and drops the connection, but a route not done shows as still
// answering on the Routing page and counts as in progress for good, and
// the trace never trims it (#2386).
func (s *Server) endBroken(f *inflight) {
	if f == nil {
		return
	}
	f.mu.Lock()
	begun := append([]*Route(nil), f.begun...)
	f.mu.Unlock()
	for _, rt := range begun {
		s.trace.update(rt, func(r *Route) {
			if r.Done {
				return
			}
			ms := time.Since(r.Time).Milliseconds()
			for i := range r.Tries {
				if t := &r.Tries[i]; !t.Done {
					t.Done, t.Status, t.Error, t.Millis = true, http.StatusInternalServerError, panicEnded, time.Since(t.Start).Milliseconds()
				}
			}
			r.Done, r.Status, r.Error, r.Millis = true, http.StatusInternalServerError, panicEnded, ms
		})
	}
}

// Active lists the agent requests in flight now, the oldest first; empty,
// never nil, when there are none.
func (s *Server) Active() []Active {
	return activeRequests(s, func(a Activity) Active { return a.Active })
}

// Activity reads the selected model and counters alongside each request.
func (s *Server) Activity() []Activity {
	return activeRequests(s, func(a Activity) Activity { return a })
}

// Read each request and its route together, without copying trace history.
func activeRequests[T any](s *Server, read func(Activity) T) []T {
	s.active.mu.Lock()
	fs := make([]*inflight, 0, len(s.active.m))
	for _, f := range s.active.m {
		fs = append(fs, f)
	}
	s.active.mu.Unlock()
	slices.SortFunc(fs, func(a, b *inflight) int { return cmp.Compare(a.id, b.id) })
	now := time.Now()
	out := make([]T, 0, len(fs))
	for _, f := range fs {
		a := Activity{Active: Active{ID: f.id, Agent: f.agent, Session: f.session, Started: f.start, Millis: now.Sub(f.start).Milliseconds()}}
		if r := f.route.Load(); r != nil {
			s.trace.mu.Lock()
			a.Route, a.Model = r.ID, r.Model
			a.Provider, a.TargetModel = r.currentTarget()
			a.CallerKey, a.CallerKeyName = r.CallerKey, r.CallerKeyName
			a.TTFT, a.LiveMs, a.EstTok = r.TTFT, r.LiveMs, r.EstTok
			a.Phase, _ = f.phase.Load().(string)
			if a.Phase == "" {
				a.Phase = r.Phase
			}
			if r.Agent != "" {
				a.Agent = r.Agent
			}
			if a.Session == "" {
				a.Session = r.Session
			}
			s.trace.mu.Unlock()
		} else {
			a.Phase, _ = f.phase.Load().(string)
		}
		out = append(out, read(a))
	}
	return out
}
