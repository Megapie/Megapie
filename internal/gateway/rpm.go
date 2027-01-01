package gateway

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// A provider's MaxRPM (coeo91 on Discord: OpenRouter's free models take 20
// requests a minute, which a limit at once of 1 doesn't keep to) is how
// many requests each of its keys or accounts — a candidate's who(), as for
// MaxConcurrency — sends the vendor in any 60 seconds. Every request that
// goes out counts: each try of the forward loop (a retry, the next key or
// account, a fallback), each request a try makes on the way (a second ask
// after the vendor refused a beta or a shape), and the gateway's own asks
// of the provider (count_tokens, System One's decisions, embeddings,
// drawing, video and search). One more waits until the oldest of the
// minute is a minute old: in the order they came, and never longer than
// rpmWait (2 minutes, or the provider's QueueWait when that is shorter).
// One that would wait longer is turned away at once with a 429 whose
// Retry-After is when it could go; one whose agent goes away while it
// waits gives its place back and is never sent.
//
// A try waits for its minute in the slot its turn in line gave it, counted
// as waiting (Lane) as nothing of it is at the vendor yet: letting the slot
// go would let those behind it book the minute first. Like a full lane, a
// key or account with no room in the minute gives way to another of its
// provider's, or of its routing group, that has room now (laneMate).
//
// The count is kept as each request's time to go, past and to come: room
// is there when fewer than the limit fall in the last minute, and else the
// next goes a minute after the limit-th from the end. Times only grow, so
// the list stays in order; one taken back (its agent gone) only leaves
// more room. Nothing waits while holding rpms.mu.

// rpmWindow is the rolling window MaxRPM counts over; tests shorten it.
var rpmWindow = time.Minute

// rpmSlack is added to the window. A request is counted when it starts to
// go, but the vendor counts it when it arrives: the first on a connection
// arrives later than the next ones by its dial and TLS handshake, so with
// the bare window the vendor could see one more than the limit in its own
// minute (TestMaxRPMWaitsForRoomInTheMinute went red under CI load, and
// does every time when the first is held 150ms on its way).
var rpmSlack = time.Second

// rpmSpan is how long a request counted stays counted.
func rpmSpan() time.Duration { return rpmWindow + rpmSlack }

// rpmLongest is the longest a request waits for room in the minute when
// the provider's QueueWait isn't shorter; tests shorten it.
var rpmLongest = 2 * time.Minute

// rpmNow is the clock the minute is read on, and rpmTimer the timer a
// request waits for room on; tests hold both, so what they check doesn't
// rest on how fast a loaded machine gets to it (#1791).
var (
	rpmNow   = time.Now
	rpmTimer = func(d time.Duration) (<-chan time.Time, func() bool) {
		t := time.NewTimer(d)
		return t.C, t.Stop
	}
)

// rpms are the times of the requests of each key or account with a MaxRPM.
type rpms struct {
	mu sync.Mutex
	m  map[string][]*rpmPlace
}

// A reservation keeps its identity when a request ahead of it leaves.
// at and earlier are read and changed under rpms.mu.
type rpmPlace struct {
	limit   int
	at      time.Time
	delay   time.Duration
	earlier chan struct{}
}

// errRPM turns a request away that would wait longer than it may for room
// in the minute: after is how long until it could go.
type errRPM struct {
	limit int
	after time.Duration
	wait  time.Duration
}

func (e *errRPM) Error() string {
	return fmt.Sprintf("%d requests a minute is its limit, and the next could go in %.0fs, longer than a request waits (%.0fs)", e.limit, math.Ceil(e.after.Seconds()), e.wait.Seconds())
}

// retryAfter is e's Retry-After, in whole seconds, at least 1.
func (e *errRPM) retryAfter() string {
	return retrySeconds(e.after)
}

// rpmWait is how long a request to p waits for room in the minute at most.
func rpmWait(p provider.Provider) time.Duration {
	if w := time.Duration(p.QueueWait) * time.Second; w > 0 && w < rpmLongest {
		return w
	}
	return rpmLongest
}

// prune drops who's times a minute (and rpmSlack) old or older, at now.
func (l *rpms) prune(who string, now time.Time) []*rpmPlace {
	ts := l.m[who]
	i := 0
	for i < len(ts) && !ts[i].at.After(now.Add(-rpmSpan())) {
		i++
	}
	clear(ts[:i])
	ts = ts[i:]
	if len(ts) == 0 {
		delete(l.m, who)
		return nil
	}
	l.m[who] = ts
	return ts
}

// rpmOpening returns zero when the current minute still has room.
func rpmOpening(ts []*rpmPlace, limit int) time.Time {
	if len(ts) < limit {
		return time.Time{}
	}
	return ts[len(ts)-limit].at.Add(rpmSpan())
}

// reserve takes who's next time to go, at most longest from now (0: no
// bound): now when the minute has room, else a minute (and rpmSlack) after
// the limit-th from the end.
func (l *rpms) reserve(who string, limit int, longest time.Duration, now time.Time) (*rpmPlace, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string][]*rpmPlace{}
	}
	ts := l.prune(who, now)
	at := rpmOpening(ts, limit)
	if at.IsZero() {
		at = now
	}
	if d := at.Sub(now); longest > 0 && d > longest {
		return nil, &errRPM{limit: limit, after: d, wait: longest}
	}
	p := &rpmPlace{limit: limit, at: at, delay: at.Sub(now)}
	l.m[who] = append(ts, p)
	return p, nil
}

// A canceled reservation frees the earliest opening, not the tail of the queue.
func (l *rpms) giveBack(who string, p *rpmPlace) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ts := l.m[who]
	i := slices.Index(ts, p)
	if i < 0 {
		return
	}
	ts = slices.Delete(ts, i, i+1)
	if len(ts) == 0 {
		delete(l.m, who)
		return
	}
	l.m[who] = ts
	now := rpmNow()
	// A returned time can already be in the past. Count the next request
	// from now in that case, and space the ones behind it from its new time.
	for j := i; j < len(ts); j++ {
		next := ts[j]
		if !next.at.After(now) {
			continue
		}
		at := rpmOpening(ts[:j], next.limit)
		if at.Before(now) {
			at = now
		}
		if j > 0 && at.Before(ts[j-1].at) {
			at = ts[j-1].at
		}
		if at.Before(next.at) {
			next.at = at
			if next.earlier != nil {
				close(next.earlier)
				next.earlier = nil
			}
		}
	}
}

// wait waits for room in who's minute and counts the request in it. It
// answers the reserved time (to return if the try is abandoned) and how
// long it waited. It returns an *errRPM, with nothing counted, when
// the wait would be longer than longest, or ctx's error when ctx ended
// first, its time given back. A limit of 0 counts nothing.
func (l *rpms) wait(ctx context.Context, who string, limit int, longest time.Duration) (time.Time, time.Duration, error) {
	if limit <= 0 {
		return time.Time{}, 0, nil
	}
	now := rpmNow()
	p, err := l.reserve(who, limit, longest, now)
	if err != nil {
		return time.Time{}, 0, err
	}
	at, err := l.waitMinute(ctx, p, nil, nil)
	if err != nil {
		l.giveBack(who, p)
		return time.Time{}, rpmNow().Sub(now), err
	}
	return at, at.Sub(now), nil
}

var errEarlier = errors.New("earlier opening in the minute")

func (l *rpms) waitMinute(ctx context.Context, p *rpmPlace, lanes *lanes, move func() (bool, time.Time)) (time.Time, error) {
	if p.delay == 0 {
		return p.at, nil
	}
	defer notePhase(ctx, phaseRPM)()
	for {
		l.mu.Lock()
		at := p.at
		p.earlier = make(chan struct{})
		earlier := p.earlier
		l.mu.Unlock()
		d := at.Sub(rpmNow())
		if d <= 0 {
			return at, nil
		}
		ch, stop := rpmTimer(d)
		err := awaitRoom(ctx, lanes, ch, nil, earlier, move)
		stop()
		if err != errEarlier {
			return at, err
		}
	}
}

func (l *rpms) free(who string, limit int) bool {
	return l.opensAt(who, limit).IsZero()
}

func (l *rpms) opensAt(who string, limit int) time.Time {
	if limit <= 0 {
		return time.Time{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return rpmOpening(l.prune(who, rpmNow()), limit)
}

// used is how many requests of who's are counted in its minute now, to go
// or gone.
func (l *rpms) used(who string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		return 0
	}
	return len(l.prune(who, rpmNow()))
}

// rpmTicket, on a request's context, counts each request made with it
// against who's MaxRPM as it goes out (rpmTransport), waiting at most
// longest (0: no bound). paid is a place the forward loop took already,
// which the first request uses. A try can return that place until then.
type rpmTicket struct {
	l       *rpms
	id      string
	place   *rpmPlace
	who     string
	limit   int
	longest time.Duration
	paid    atomic.Bool
}

type rpmKey struct{}

// meterWho is p's key or account as its limits count it: candidate.who for a
// provider not planned as a candidate.
func meterWho(p provider.Provider) string {
	switch {
	case p.Account != nil && p.Account.User != "":
		return (&candidate{p: p}).restKey()
	case p.Account == nil && p.Key != "":
		return (&candidate{p: p}).who()
	}
	return p.ID
}

// metered is ctx with requests made with it counted against p's MaxRPM
// for who, "" for p's own key or account. One counted for who already is
// kept, and so is the forward loop's for a try of p: a try's own requests
// are counted against the key or account the try is of.
func (s *Server) metered(ctx context.Context, p provider.Provider, who string) context.Context {
	limit := p.RPMLimit()
	if limit <= 0 {
		return ctx
	}
	if who == "" {
		who = meterWho(p)
	}
	if t, ok := ctx.Value(rpmKey{}).(*rpmTicket); ok && (t.who == who || t.place != nil && t.id == p.ID) {
		return ctx
	}
	t := &rpmTicket{l: &s.rpms, who: who, limit: limit, longest: rpmWait(p)}
	return t.attach(ctx)
}

// Only the first request of a try has a bounded wait. Later requests
// (for example, after a beta refusal) wait for room so a local limit
// cannot put an account at rest mid-try.
func (l *rpms) book(c *candidate) (*rpmTicket, time.Duration, error) {
	return l.bookWithin(c, rpmWait(c.p))
}

// bookNow is book for one that goes now or not at all: opens is when the
// minute has room when it has none.
func (l *rpms) bookNow(c *candidate) (t *rpmTicket, opens time.Time) {
	t, _, err := l.bookWithin(c, time.Nanosecond)
	if e := (*errRPM)(nil); errors.As(err, &e) {
		opens = rpmNow().Add(e.after)
	}
	return t, opens
}

func (l *rpms) bookWithin(c *candidate, longest time.Duration) (*rpmTicket, time.Duration, error) {
	limit := c.p.RPMLimit()
	if limit <= 0 {
		return nil, 0, nil
	}
	who := c.who()
	now := rpmNow()
	place, err := l.reserve(who, limit, longest, now)
	if err != nil {
		return nil, 0, err
	}
	t := &rpmTicket{l: l, id: c.p.ID, who: who, limit: limit, place: place}
	t.paid.Store(true)
	return t, place.delay, nil
}

func (t *rpmTicket) discard() {
	if t != nil && t.paid.CompareAndSwap(true, false) {
		t.l.giveBack(t.who, t.place)
	}
}

func (t *rpmTicket) attach(ctx context.Context) context.Context {
	if t == nil {
		return ctx
	}
	return context.WithValue(ctx, rpmKey{}, t)
}

// rpmTransport counts each request whose context has a ticket against its
// MaxRPM before it goes out, waiting for room in the minute.
type rpmTransport struct{ next http.RoundTripper }

func (t rpmTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if tk, ok := r.Context().Value(rpmKey{}).(*rpmTicket); ok && !tk.paid.CompareAndSwap(true, false) {
		if _, _, err := tk.l.wait(r.Context(), tk.who, tk.limit, tk.longest); err != nil {
			if r.Body != nil {
				r.Body.Close()
			}
			var e *errRPM
			if errors.As(err, &e) {
				who, _ := refusalNames(access.Caller(r.Context())).restName(tk.who)
				return nil, fmt.Errorf("%s: %w", who, err)
			}
			return nil, err
		}
	}
	// its headers, both ways, for the call it is for (wire_headers.go)
	done := upstreamBegins(r, "")
	res, err := t.next.RoundTrip(r)
	done(res, err)
	return res, err
}
