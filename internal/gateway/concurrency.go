package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A provider's MaxConcurrency (Discord, Lemon: a Codex account is
// risk-controlled past five or six requests at once) is how many requests
// may be out at the vendor at once on each of its keys or accounts — the
// key, the account, else the provider: a candidate's who(). One more waits
// in a queue of no bound, in the order it came, and is sent when one out
// is done: its reply read to the end, or the agent gone. A request whose
// agent goes away while it waits leaves the queue and is never sent.
//
// Waiting is not failing: a request queued is never passed to a fallback
// for want of a free slot, and the key or account it waits for doesn't
// rest. That is what the setting is
// for — the vendor sees no more than that many — and what is waited is
// told in the route's try (Try.Queued).

// lanes are the slots of each key or account with a limit, and the count
// of those out on one without (limit 0), which take no slot and never wait.
type lanes struct {
	mu sync.Mutex
	m  map[string]*lane
	// freed is closed, and made afresh, each time a slot of any lane is
	// given back or a rest is lifted (signal): a request waiting in one
	// lane looks then for another with room (waitMate)
	freed chan struct{}
	turns map[string]*turnHistory
	idles int // turns waiting in idle, for tests
}

// A lane can empty and disappear between two readings of the same
// account. Its spending history lasts across those gaps (#6958).
type turnHistory struct {
	// check serializes reading usage, learning its cost and reserving
	// a turn. Never wait for it with lanes.mu held.
	check sync.Mutex
	spend turnSpend

	// Counted under lanes.mu with the lane's active requests.
	planned int // reserved before taking a lane
	back    int // finished
	read    int // finished when the latest reported usage was requested
	ended   time.Time
}

func (l *lanes) history(who string) *turnHistory {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.historyLocked(who)
}

func (l *lanes) historyLocked(who string) *turnHistory {
	if l.turns == nil {
		l.turns = make(map[string]*turnHistory)
	}
	h := l.turns[who]
	if h == nil {
		h = &turnHistory{}
		l.turns[who] = h
	}
	return h
}

// began notes that one of who's turns goes upstream now, and answers
// the reading its reply will bring: the turns come back by now. That
// counts as read (readThrough) once the reply tells it (readClaim.told),
// not as the turn goes: till then the reading is the one before, without
// them, and taken to have them a turn near the cap saw a reading that
// hadn't moved over five turns, took each to spend a fifth of a point,
// and two more four-point turns went past a 90% cap (#9137).
func (l *lanes) began(who string) readClaim {
	l.mu.Lock()
	defer l.mu.Unlock()
	return readClaim{l: l, who: who, n: l.historyLocked(who).back}
}

// readClaim is what the reading a turn's reply tells has: the first n
// turns come back on who.
type readClaim struct {
	l   *lanes
	who string
	n   int
}

// told notes that the reply told its reading.
func (c readClaim) told() {
	if c.l != nil {
		c.l.readThrough(c.who, c.n)
	}
}

type readClaimKey struct{}

// withReadClaim is ctx carrying the claim of the turn it sends, for its
// reply to make good (toldReading).
func withReadClaim(ctx context.Context, c readClaim) context.Context {
	return context.WithValue(ctx, readClaimKey{}, c)
}

// toldReading notes that the reply to the turn ctx sends told its
// account's usage.
func toldReading(ctx context.Context) {
	if c, ok := ctx.Value(readClaimKey{}).(readClaim); ok {
		c.told()
	}
}

// A fresh reading and the replies of outstanding turns both advance
// read. Publishing either halfway through a check pairs old usage with
// a newer turn count and can exceed the cap (#9237).
func (l *lanes) readThrough(who string, n int) {
	if n == 0 {
		return
	}
	h := l.history(who)
	h.check.Lock()
	defer h.check.Unlock()
	l.mu.Lock()
	h.read = max(h.read, n)
	l.mu.Unlock()
}

// plan counts a turn out on who before it takes its lane, and gives back
// the func that stops counting it: called once its lane counts it, or as
// it leaves.
func (l *lanes) plan(who string) func() {
	l.mu.Lock()
	h := l.historyLocked(who)
	h.planned++
	l.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			h.planned--
			l.signalLocked()
			l.mu.Unlock()
		})
	}
}

// signalLocked wakes every request waiting in a lane to look for another
// with room. l.mu is held.
func (l *lanes) signalLocked() {
	if l.freed != nil {
		close(l.freed)
		l.freed = nil
	}
}

// signal is signalLocked, taking l.mu.
func (l *lanes) signal() {
	l.mu.Lock()
	l.signalLocked()
	l.mu.Unlock()
}

// lane is one key's or account's: how many slots are taken, by how many
// that still wait for their minute (rpm.go), and who waits for one, first
// first.
type lane struct {
	limit  int
	busy   int
	minute int
	queue  []chan struct{}
}

func (ln *lane) free(limit int) bool {
	return ln == nil || limit <= 0 || ln.busy < limit && len(ln.queue) == 0
}

// Existing waiters get first use of a limit that rose or was lifted.
// An absent lane stays absent until a request actually takes it.
func (l *lanes) roomLocked(who string, limit int) bool {
	ln := l.m[who]
	if ln != nil {
		ln.limit = limit
		ln.grant()
	}
	return ln.free(limit)
}

func (l *lanes) enterLocked(who string, limit int) *lane {
	ln := l.m[who]
	if ln == nil {
		if l.m == nil {
			l.m = make(map[string]*lane)
		}
		ln = &lane{limit: limit}
		l.m[who] = ln
	}
	ln.busy++
	return ln
}

// Its own limit (#892) and the queue's bound and wait. A key or account
// may have a limit of its own, over the provider's (provider.LaneLimit),
// and the count is the lane's whatever asks for it: a model, a routing
// group or an agent. A provider's QueueLimit bounds how many wait for each
// of its lanes: one more is turned away at once (errQueueFull), and one
// that waited QueueWait seconds is turned away (errQueueWait) and leaves
// the queue. One set to queue none (NoQueue, hxy920830 on X) turns away
// at once a request that finds every slot taken. Turned away, a try is
// passed on as a failure that rests
// nobody: to the next key, account or member, else told to the agent as a
// 429 in its API's own shape, with Retry-After.
//
// A full one gives way first. Where the request has another key or
// account of the same provider, or another member of its routing group,
// with a slot free now and not resting, that one is asked first and the
// full one keeps its place after it (laneMate): a group spreads its
// requests over members with room before any waits. A fallback provider is
// never asked for want of a slot — it is another vendor, often a paid one
// — and a request whose keys and accounts are all full waits in the queue
// of the one routing chose, but not for it alone: each time a slot of any
// lane is given back (lanes.freed), a rest of one of the others ends or is
// lifted, it looks again, and the first of the others in routing's order
// with a slot free, not resting and not held back as a reserve as its
// provider's accounts stand now (waitMate) takes it, its slot taken for
// it as it leaves the queue (errMoved). 01huadalang on Discord: three
// ZCode accounts at three at once, the first two resting after a 405; once
// they were back, the requests already waiting for the third waited on
// behind its long turns, in every routing, until its own were cut by hand.
// A kept request within a turn instead waits on its own account, still
// bounded by QueueLimit and QueueWait (staysWithin, #9058).

// errQueueFull and errQueueWait turn a request away from a lane: its queue
// at its bound, or the request waited as long as it may.
var (
	errQueueFull = errors.New("queue full")
	errQueueWait = errors.New("waited too long")
)

// errMoved is a request that left its lane's queue for another key or
// account with room (waitMate): nobody failed, and it is asked there.
var errMoved = errors.New("gave way to one with room")

// laneRecheck is how often a request waiting in a lane looks again for
// another with room with nothing given back meanwhile: a minute's room
// (MaxRPM) comes back with nothing said.
const laneRecheck = 5 * time.Second

// take waits for a slot with at most queue waiting (0: no bound, below 0: none,
// the provider's NoQueue) for at most
// wait (0: as long as it takes): errQueueFull, errQueueWait, or ctx's
// error when it ended first, with no slot taken. waited is how long it
// stood in the queue: 0 when a slot was free at once or there is no
// limit, so a request that never queued never reads as queued (#2153).
// move, when not nil, is asked while it waits — at once, each time a slot
// of any lane is given back, at the time it names and every laneRecheck —
// whether the request goes to another key or account instead (waitMate,
// which takes that one's slot): true leaves the queue with errMoved.
func (l *lanes) take(ctx context.Context, who string, limit, queue int, wait time.Duration, move func() (bool, time.Time)) (release seatRelease, waited time.Duration, err error) {
	ln, waited, err := l.takeSlot(ctx, who, limit, queue, wait, move)
	if err != nil {
		return nil, waited, err
	}
	return l.releaser(who, ln, nil), waited, nil
}

func (l *lanes) takeSlot(ctx context.Context, who string, limit, queue int, wait time.Duration, move func() (bool, time.Time)) (held *lane, waited time.Duration, err error) {
	l.mu.Lock()
	if l.roomLocked(who, limit) {
		ln := l.enterLocked(who, limit)
		l.mu.Unlock()
		return ln, 0, nil
	}
	ln := l.m[who]
	if queue < 0 || queue > 0 && len(ln.queue) >= queue {
		// at its bound, or it queues none (NoQueue): turned away at once
		l.mu.Unlock()
		return nil, 0, errQueueFull
	}
	ch := make(chan struct{})
	// mark the wait phase before releasing l.mu so Active() already reads
	// "slot" the moment Waiting increments for observers
	defer notePhase(ctx, phaseSlot)()
	ln.queue = append(ln.queue, ch)
	l.mu.Unlock()
	queued := time.Now()
	var timeout <-chan time.Time
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		timeout = t.C
	}
	err = awaitRoom(ctx, l, ch, timeout, nil, move)
	if err == nil {
		return ln, time.Since(queued), nil
	}
	waited = time.Since(queued)
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, c := range ln.queue {
		if c == ch {
			ln.queue = append(ln.queue[:i], ln.queue[i+1:]...)
			l.drop(who, ln)
			return nil, waited, err
		}
	}
	// granted as it gave up: the slot is given on to the next
	l.returnLocked(who, ln)
	l.signalLocked()
	return nil, waited, err
}

// A slot grant and a minute timer both wait on the same member changes.
func awaitRoom[T any](ctx context.Context, l *lanes, ch <-chan T, timeout <-chan time.Time, earlier <-chan struct{}, move func() (bool, time.Time)) error {
	for {
		var freed chan struct{}
		var again <-chan time.Time
		var t *time.Timer
		if move != nil {
			l.mu.Lock()
			if l.freed == nil {
				l.freed = make(chan struct{})
			}
			freed = l.freed
			l.mu.Unlock()
			select {
			case <-ch:
				return nil // its turn came first: it goes where it waited
			default:
			}
			ok, next := move()
			if ok {
				return errMoved
			}
			d := laneRecheck
			if !next.IsZero() {
				d = min(d, max(time.Until(next), time.Millisecond))
			}
			t = time.NewTimer(d)
			again = t.C
		}
		select {
		case <-ch:
			if t != nil {
				t.Stop()
			}
			return nil
		case <-ctx.Done():
			if t != nil {
				t.Stop()
			}
			return ctx.Err()
		case <-earlier:
			if t != nil {
				t.Stop()
			}
			return errEarlier
		case <-timeout:
			if t != nil {
				t.Stop()
			}
			return errQueueWait
		case <-freed:
		case <-again:
		}
		if t != nil {
			t.Stop()
		}
	}
}

// laneMate is where, after i, the first candidate is with a slot free now
// and room in its minute — another key or account of cands[i]'s provider,
// or with group (a routing group) any member — when cands[i]'s key or account is
// full, or has sent its MaxRPM in the last minute, or its member is full
// at its group's cap on it (member_caps.go); -1 when it isn't
// full, gave way once already, or none has room. A reserve is never one
// (keepAtOnce): it is held back for its provider not to be used from more
// accounts at once than it lets be, and a full lane is not a failure. Nor
// is one resting: its lane is free because it is resting, and a request
// handed to it for want of a slot would only ask it again before its rest
// is out. Nor one signed out, whose lane is always free: a full member
// gave each request to it, to be refused (FarSignalX on X).
func (s *Server) laneMate(cands []candidate, i int, group bool, gave map[string]bool) int {
	c := &cands[i]
	seat := c.laneSeat()
	if gave[seat] || s.ready(c) {
		return -1
	}
	signedOut := provider.SignedOut()
	for j := i + 1; j < len(cands); j++ {
		m := &cands[j]
		if m.laneSeat() == seat || !group && m.p.ID != c.p.ID || m.reserve > 0 {
			continue
		}
		if _, resting := restedUntil(m); resting || signedOut.Out(&m.p) {
			continue
		}
		if s.ready(m) {
			return j
		}
	}
	return -1
}

// restedUntil is when c's rest ends, and whether it rests now: its key's
// or account's, else its model's (restingOf, without reading a key's
// allowance again).
func restedUntil(c *candidate) (time.Time, bool) {
	r, ok := restOf(c.restKey())
	if !ok && c.restID() != c.restKey() {
		r, ok = restOf(c.restID())
	}
	return r.Until, ok
}

// waitMate is, for a request waiting in the full lane of cands[i], the
// first other candidate in routing's order that would take it now, with
// its whole seat taken for it (there): another key or account of cands[i]'s
// provider, or with group any member (as laneMate), not tried yet by this
// request, not one that gave way (gave), not resting nor signed out, with
// a slot free and room in its minute, and not held back as a reserve as
// its provider's accounts stand now (keepAtOnce over them as the rests are now, so a
// reserve that took a seat while the first rested gives it back once they
// are back). Those after i come first, then the remaining planned
// candidates. When none qualifies, next is when the first one waiting
// for a rest or a full minute can be asked again (zero for none).
// A fallback provider is never one, as with laneMate. turns is whether the
// request takes an account's one turn near its cap, as a chat does.
func (s *Server) waitMate(owned []memberCap, cands []candidate, i int, group bool, gave map[string]bool, planned []candidate, turns bool) (mate *candidate, there attemptSeat, next time.Time) {
	again := func(at time.Time) {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	c := &cands[i]
	who := c.laneSeat()
	type route struct{ id, model string }
	seen := make(map[route]bool, i+1)
	for j := 0; j < i; j++ {
		seen[route{cands[j].laneSeat(), cands[j].model}] = true
	}
	reserves := map[route]map[string]bool{}
	signedOut := provider.SignedOut()
	for _, cs := range [][]candidate{cands[i+1:], planned} {
		for j := range cs {
			m := &cs[j]
			if !group && m.p.ID != c.p.ID {
				continue
			}
			seat := m.laneSeat()
			key := route{seat, m.model}
			if seat == who || gave[seat] || seen[key] {
				continue
			}
			seen[key] = true
			if until, resting := restedUntil(m); resting {
				again(until)
				continue
			}
			if signedOut.Out(&m.p) {
				continue
			}
			groupKey := route{m.p.ID, m.model}
			held, known := reserves[groupKey]
			if !known {
				held = reservesNow(m, cands, planned)
				reserves[groupKey] = held
			}
			account := m.who()
			if held[account] {
				continue
			}
			var near, capped bool
			if turns {
				near, capped = s.nearMate(m, time.Now())
			}
			if capped {
				continue
			}
			var opens time.Time
			slot, err := s.lanes.takeAvailable(m.caps, owned, account, m.p.LaneLimit(), func() (ok bool) {
				if !near {
					there.minute, opens = s.rpms.bookNow(m)
					return opens.IsZero()
				}
				// its usage is read again before it goes, and no other
				// turn goes there meanwhile: it books its minute then
				opens = s.rpms.opensAt(account, m.p.RPMLimit())
				if !opens.IsZero() || s.lanes.turnsLocked(account).out > 0 {
					return false
				}
				there.turn, ok = s.nearCap.tryTake(account, s.lanes.signal)
				return ok
			})
			if err != nil {
				if !opens.IsZero() {
					again(opens)
				}
				continue
			}
			there.release = s.lanes.releaser(account, slot, m.caps)
			chosen := *m
			chosen.reserve = 0
			return &chosen, there, time.Time{}
		}
	}
	return nil, attemptSeat{}, next
}

func reservesNow(m *candidate, cands, planned []candidate) map[string]bool {
	n := m.p.AtOnce()
	if n <= 0 {
		return nil
	}
	var all []*candidate
	held := map[string]bool{}
	for _, cs := range [][]candidate{cands, planned} {
		for i := range cs {
			o := &cs[i]
			if o.p.ID != m.p.ID || o.model != m.model {
				continue
			}
			who := o.who()
			if !held[who] {
				all = append(all, o)
				held[who] = true
			}
		}
	}
	if len(all) <= n {
		return nil
	}
	keep, _ := accountsAtOnce(n, all)
	for i, kept := range keep {
		if kept {
			delete(held, all[i].who())
		}
	}
	return held
}

// movedAhead is cands with m at i, ahead of the one there, which keeps its
// place after it, and m left out where it stood after i.
func movedAhead(cands []candidate, i int, m *candidate) []candidate {
	cs := slices.Clone(cands)
	for j := i + 1; j < len(cs); j++ {
		if cs[j].laneSeat() == m.laneSeat() && cs[j].model == m.model {
			cs = slices.Delete(cs, j, j+1)
			break
		}
	}
	return slices.Insert(cs, i, *m)
}

// dropReserves leaves out, of the candidates after i, the reserves of
// provider id (keepAtOnce).
func dropReserves(cands []candidate, i int, id string) []candidate {
	tail := lessThose(cands[i+1:], func(m *candidate) bool { return m.reserve > 0 && m.p.ID == id })
	return append(slices.Clone(cands[:i+1]), tail...)
}

// ready is whether c's request would go at once: a slot free in its lane
// and in each of its members' (member_caps.go), and room in its minute
// (rpm.go).
func (s *Server) ready(c *candidate) bool {
	who := c.who()
	return s.lanes.seatFree(c.caps, who, c.p.LaneLimit()) && s.rpms.free(who, c.p.RPMLimit())
}

// laneMessage tells the agent why its request was turned away by c's
// queue: full, or waited out.
func laneMessage(ctx context.Context, c *candidate, err error, queued int64) string {
	if e := (*errGroupSpent)(nil); errors.As(err, &e) {
		return e.Error()
	}
	label := c.replyLabel(ctx)
	if e := (*errRPM)(nil); errors.As(err, &e) {
		return fmt.Sprintf("%s: %s; try again then", label, e.Error())
	}
	if e := (*errMemberFull)(nil); errors.As(err, &e) {
		return memberFullMessage(c, label, e, queued)
	}
	lim := c.p.LaneLimit()
	if errors.Is(err, errQueueFull) && c.p.NoQueue {
		return fmt.Sprintf("%s: %d requests at once is its limit, all in use, and it is set to queue none; try again shortly", label, lim)
	}
	if errors.Is(err, errQueueFull) {
		return fmt.Sprintf("%s: %d requests at once is its limit, and its queue is full (%d waiting); try again shortly", label, lim, c.p.QueueLimit)
	}
	return fmt.Sprintf("%s: %d requests at once is its limit, and this one waited %.1fs for a free slot, as long as it may (%ds); try again shortly", label, lim, float64(queued)/1000, c.p.QueueWait)
}

// A lane slot limits concurrency. Only an attempt made with that slot
// counts toward the account's next usage reading.
type seatRelease func(attempted bool)

func (r *seatRelease) discard() {
	if *r != nil {
		(*r)(false)
		*r = nil
	}
}

func (r seatRelease) finish() { r(true) }

func (l *lanes) releaser(who string, account *lane, members []memberCap) seatRelease {
	return func(attempted bool) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if account == nil {
			return
		}
		if attempted {
			h := l.historyLocked(who)
			h.ended = time.Now()
			h.back++
		}
		l.releaseLocked(who, account, members)
		account = nil
	}
}

// A reservation dropped before a request goes out counts no turn.
func (l *lanes) undo(who string, account *lane, members []memberCap) {
	if account == nil && len(members) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.releaseLocked(who, account, members)
}

// A busy member stays in l.m until its last slot is returned (drop).
// Wake waiters only once all parts of the seat are free.
func (l *lanes) releaseLocked(who string, account *lane, members []memberCap) {
	if account != nil {
		l.returnLocked(who, account)
	}
	for i := len(members) - 1; i >= 0; i-- {
		key := members[i].key
		l.returnLocked(key, l.m[key])
	}
	l.signalLocked()
}

func (l *lanes) returnLocked(who string, ln *lane) {
	ln.busy--
	ln.grant()
	l.drop(who, ln)
}

// A reading includes at most the turns already back when it was
// requested. Compare it with the completed and pending turns under
// one lock, as a turn can finish while the usage is being checked.
type laneTurns struct {
	out, back, read int
	ended           time.Time
}

func (l *lanes) turnsOf(who string) laneTurns {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.turnsLocked(who)
}

func (l *lanes) turnsLocked(who string) laneTurns {
	h := l.historyLocked(who)
	out := h.planned
	if ln := l.m[who]; ln != nil {
		out += ln.busy
	}
	return laneTurns{out: out, back: h.back, read: h.read, ended: h.ended}
}

// idle waits till no turn is out on who or about to be, or ctx ends.
func (l *lanes) idle(ctx context.Context, who string) error {
	for {
		l.mu.Lock()
		if l.turnsLocked(who).out == 0 {
			l.mu.Unlock()
			return nil
		}
		if l.freed == nil {
			l.freed = make(chan struct{})
		}
		freed := l.freed
		l.idles++
		l.mu.Unlock()
		var err error
		select {
		case <-freed:
		case <-ctx.Done():
			err = ctx.Err()
		}
		l.mu.Lock()
		l.idles--
		l.mu.Unlock()
		if err != nil {
			return err
		}
	}
}

// idling is how many turns wait in idle.
func (l *lanes) idling() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.idles
}

// grant lets those first in the queue go while there is room.
func (ln *lane) grant() {
	for len(ln.queue) > 0 && (ln.limit <= 0 || ln.busy < ln.limit) {
		ln.busy++
		close(ln.queue[0])
		ln.queue = ln.queue[1:]
	}
}

// awaitsMinute counts one that has who's slot among those waiting, not out,
// till the func it gives back is called: its minute has yet to come.
func (l *lanes) awaitsMinute(who string) (done func()) {
	count := func(n int) {
		l.mu.Lock()
		l.m[who].minute += n
		l.mu.Unlock()
	}
	count(1)
	return func() { count(-1) }
}

// drop forgets a lane nobody holds or waits on.
func (l *lanes) drop(who string, ln *lane) {
	if ln.busy <= 0 && len(ln.queue) == 0 && l.m[who] == ln {
		delete(l.m, who)
	}
}

// Lane is how a key's or account's requests stand: out at the vendor, and
// waiting their turn.
type Lane struct {
	Busy    int `json:"busy"`
	Waiting int `json:"waiting"`
	Limit   int `json:"limit"`
}

// concurrency tells each key's or account's Lane. It names the accounts,
// so it answers as quotas does: this machine, or one with the key of the
// gateway shared on the local network. Beside them it tells the whole
// gateway's count, limit or none (#2132, for a status bar). Requests and
// waiting count the same active list, including those waiting for a turn,
// a slot or a rate limit. Tools counts Claude Code turns waiting on their
// caller's tool results separately. When idle the counts are 0 and the
// list is [].
func (s *Server) concurrency(w http.ResponseWriter, r *http.Request) {
	if !local(r) && !sharedWith(r) {
		writeError(w, provider.Chat, http.StatusForbidden, "MegaPie's concurrency is told to another machine only when MegaPie is shared on the local network and the request carries its API key")
		return
	}
	if refuseHeld(w, r, heldRefused) {
		return
	}
	active := s.Active()
	waiting := 0
	for _, a := range active {
		if a.Waiting() {
			waiting++
		}
	}
	writeJSON(w, 200, map[string]any{
		"object": "concurrency", "data": s.Lanes(), "keys": s.KeyLanes(),
		"requests": len(active), "waiting": waiting, "tools": s.subscription.parked(), "active": active,
	})
}

// Lanes is how each key or account with requests out or waiting stands,
// limit or none (Limit 0), by its who (provider, provider#key,
// provider@account). A group's member's (memberLane) is not one: its
// requests are counted on their key's or account's too.
func (s *Server) Lanes() map[string]Lane {
	s.lanes.mu.Lock()
	defer s.lanes.mu.Unlock()
	out := map[string]Lane{}
	for who, ln := range s.lanes.m {
		if strings.HasPrefix(who, provider.GroupPrefix) {
			continue
		}
		out[who] = Lane{Busy: ln.busy - ln.minute, Waiting: ln.minute + len(ln.queue), Limit: ln.limit}
	}
	return out
}
