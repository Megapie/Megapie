package gateway

// Near its cap, one turn at a time (dyzdyz010 on Discord: capped at 90%,
// used to 100%). Routing holds a capped account by its last reading, and
// turns sent together were each planned on the same one: an account a
// point under its cap took every one of them, and went as far past it as
// they used between them. Within nearCapPoints of a usage cap set on it,
// an account takes one turn at a time. A turn that finds it busy goes to
// the next account or member when there is one, the account kept behind
// them; else it waits for the turn before it. Once its turn comes it is
// held by what is known then: the reading the reply before it left
// (Codex's codex.rate_limits, Claude's rate_limit_event), or, when that
// reply told nothing, the usage read again now (at most carefulWait).
//
// A reply tells the usage as its turn begins, without that turn, and turns
// sent before the account came near its cap may still be out on it, other
// sessions' among them (yalifesign on X: capped at 90%, four or five
// sessions at once, used to 100%). So a turn near the cap also waits for
// every turn out on the account to come back, and reads its usage again
// when one came back since it was last read. The cap is then passed by
// the turns out as the account came near it, then by one turn at most,
// not by every turn at once.
//
// The turn is the first thing of an account's a request takes, after its
// gateway key's slot and before the slots and the minute (attemptSeat): it
// waits for the turn, and for those out to come back, with none of the
// account's slots, which they may be waiting for. One that waits for
// another account goes to one near its cap only with the turn and the
// slots there both free (waitMate).

import (
	"context"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// nearChecked, for tests, is told each try's near-cap check, right after
// it, before the try is counted out on the account.
var nearChecked func(near bool)

// nearPlanned, for tests, runs as each try's account is about to be
// checked near its cap, after the request was planned on its reading:
// the pause a busy machine puts there.
var nearPlanned func()

// nearCapPoints is how many points under a cap an account takes one turn at a
// time: as careful caps read again (carefulNear), a turn of a big model
// on a small plan spending a few points.
const nearCapPoints = carefulNear

// nearCaps is each account's one turn near its cap, by candidate.who().
type nearCaps struct {
	mu    sync.Mutex
	slots map[string]chan struct{}
	wait  int // turns waiting for a slot, for tests
}

func (n *nearCaps) slot(who string) chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.slots == nil {
		n.slots = map[string]chan struct{}{}
	}
	s, ok := n.slots[who]
	if !ok {
		s = make(chan struct{}, 1)
		n.slots[who] = s
	}
	return s
}

// waiting is how many turns wait for an account's turn near its cap.
func (n *nearCaps) waiting() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.wait
}

// tryTake takes who's turn when it is free, and gives back its release,
// which calls wake: a request waiting elsewhere can take the turn then.
func (n *nearCaps) tryTake(who string, wake func()) (tryRelease, bool) {
	s := n.slot(who)
	select {
	case s <- struct{}{}:
		return releaseOnce(s, wake), true
	default:
		return nil, false
	}
}

// take waits for who's turn till ctx ends.
func (n *nearCaps) take(ctx context.Context, who string, wake func()) (tryRelease, error) {
	s := n.slot(who)
	n.mu.Lock()
	n.wait++
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		n.wait--
		n.mu.Unlock()
	}()
	select {
	case s <- struct{}{}:
		return releaseOnce(s, wake), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func releaseOnce(s chan struct{}, wake func()) tryRelease {
	return sync.OnceFunc(func() {
		<-s
		wake()
	})
}

// A turn first counts against a capped account at the usage check,
// before it takes the account's lane. Near the cap it counts only once
// the previous turns have finished and their spending was checked.
type capTurn struct {
	candidate   *candidate
	holds       *tryHolds
	queued      *time.Duration
	used, ahead float64
	seat        *attemptSeat // the one waitMate took there, if any
}

func (t *capTurn) seated() bool { return t.seat != nil && t.seat.release != nil }

// A transferred slot counts for other requests, but is neither a prior
// turn for its owner nor a reason to reserve another slot for it.
func (t *capTurn) otherTurns(l *lanes, who string) laneTurns {
	turns := l.turnsOf(who)
	if t.seated() {
		turns.out--
	}
	return turns
}

func (t *capTurn) reserve(l *lanes, who string) {
	if t.holds != nil && !t.seated() {
		t.holds.planned = l.plan(who)
	}
}

func (s *Server) planTurn(ctx context.Context, t *capTurn) (near bool, err error) {
	if nearPlanned != nil {
		nearPlanned()
	}
	// the turn that came with its seat is held till the try ends
	t.holds.near, t.seat.turn = t.seat.turn, nil
	c := t.candidate
	if _, _, watched := capWatched(c); !watched {
		return false, nil
	}
	// Take the gateway key before counting a turn or waiting for one.
	// Reversing the order leaves two requests waiting for each other
	// (ox0pine on X, one gateway key held to one provider).
	waited, err := keySlot(ctx)
	*t.queued += waited
	if err != nil {
		return false, err
	}
	// Check and count together. Parallel checks that saw no other
	// turns out took an account from 88.5% to 93% of a 90% cap (#6958).
	t.used, t.ahead, near = s.nearCapOf(t, time.Now())
	if nearChecked != nil {
		nearChecked(near)
	}
	return near, nil
}

// takeNearTurn takes the account's one turn, with every other turn there
// back, and says how its cap holds it then. later is that it may go to
// another first and has to wait for this one. A seat it was handed as the
// account came near its cap goes back before it waits: a turn it waits for
// may be waiting for that slot.
func (s *Server) takeNearTurn(ctx context.Context, tr *Route, t *capTurn, mayMove bool) (hold *capHold, later bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	c, near := t.candidate, &t.holds.near
	who := c.who()
	if *near == nil {
		*near, _ = s.nearCap.tryTake(who, s.lanes.signal)
	}
	waits := *near == nil || t.otherTurns(&s.lanes, who).out > 0
	if waits && mayMove {
		return nil, true, nil
	}
	if waits {
		t.seat.discard()
		stop := s.showQueued(ctx, tr, c, t.queued)
		if *near == nil {
			*near, err = s.nearCap.take(ctx, who, s.lanes.signal)
		}
		if err == nil {
			err = s.lanes.idle(ctx, who)
		}
		stop()
		if err != nil {
			return nil, false, err
		}
	}
	s.refreshNearCap(ctx, c, t.used, t.ahead, waits)
	return s.nearCapHeld(t, time.Now()), false, nil
}

// nearMate is whether c's account, near its cap, takes one turn at a time,
// for a request waiting elsewhere, and whether it takes none: held by a
// reading that has every turn come back. With one it hasn't, the usage is
// read again as the next turn comes, which tells (takeNearTurn).
func (s *Server) nearMate(c *candidate, now time.Time) (near, held bool) {
	t := capTurn{candidate: c}
	if _, _, near = s.nearCapOf(&t, now); !near || c.letPast {
		return false, false
	}
	turns := s.lanes.turnsOf(c.who())
	return true, turns.back <= turns.read && s.nearCapHeld(&t, now) != nil
}

// nearCapOf says whether c's account is within nearCapPoints of a usage
// cap set on it, by what is known of its usage at now and what is ahead
// of it: added to its reading, what its turns not in the reading yet will
// spend (turnSpend). It gives the share it is at for the model, and that
// estimate.
func (s *Server) nearCapOf(t *capTurn, now time.Time) (used, ahead float64, near bool) {
	c := t.candidate
	who := c.who()
	h := s.lanes.history(who)
	h.check.Lock()
	defer h.check.Unlock()
	if al, caps, ok := capWatched(c); ok {
		model := c.windowsModel()
		used, _ = al.For(model, now)
		ahead = h.spend.estimate(used, t.otherTurns(&s.lanes, who)).ahead
		near = al.NearCap(model, caps, nearCapPoints+ahead, now)
	}
	if !near {
		t.reserve(&s.lanes, who)
	}
	return used, ahead, near
}

// nearCapOf says whether c's account is within points of a usage cap set
// on it, by what is known of its usage at now, and the share it is at for
// the model.
func nearCapOf(c *candidate, now time.Time, points float64) (float64, bool) {
	al, caps, ok := capWatched(c)
	m := c.windowsModel()
	if !ok || !al.NearCap(m, caps, points, now) {
		return 0, false
	}
	used, _ := al.For(m, now)
	return used, true
}

// capWatched is c's account's allowance as last known, and the caps that
// hold it, when it has any that count the model.
func capWatched(c *candidate) (provider.Allowance, provider.WindowCaps, bool) {
	a := c.p.Account
	caps, watch := accountLimits(&c.p, a, c.model)
	if !watch {
		return nil, provider.WindowCaps{}, false
	}
	// a window kept to its pace is held by its reading alone: a turn past
	// its line costs a wait of minutes, not the rest of the window
	caps.Paces = nil
	al, ok := allowances(a.UsageAgent())[a.User]
	return al, caps, ok
}

// turnSpend learns what a turn spends on each account, by candidate.who():
// as its usage moves up, by how much, over the turns that reading has
// that the one before it hadn't. A reply tells the usage as its turn
// begins, so turns out at the vendor, and those come back since the turn
// whose reply told it began, are in no reading yet: what they will spend
// is ahead of the reading.
//
// Turns don't spend alike: a long conversation, a cache missed or a
// compaction spends several points of a small plan's five hours in one
// turn, its neighbours a fraction of one (yalifesign on X again: capped
// at 90%, used to 100%). So a turn is taken to spend the most one has
// spent there in that window, not what they spent on average, and, till
// that is known, a few points.
type turnSpend struct {
	known bool
	used  float64 // the usage last known
	turns int     // turns come back that reading has
	read  int     // turns come back the latest reading has, moved or not
	// per is the most a turn spent in the window, at most maxTurnSpend;
	// learned once the usage moved over turns read. renewed: the window
	// renewed since, and what was learned in the one before stands till
	// a turn spends in this one
	per              float64
	learned, renewed bool
}

// maxTurnSpend bounds what one turn is taken to spend: a reading that
// moved by what the vendor's own app spent too is not one turn's.
const maxTurnSpend = 2 * nearCapPoints

type turnEstimate struct {
	ahead float64 // turns not yet covered by the reading
	own   float64 // this turn, once there is a cost to learn from
}

// estimate uses the same spending history for the outstanding turns and
// for this one. A compaction may update it while a request is in flight.
// Counting every turn come back as read, the turns of five sessions sent
// together, out as the reading was told, were never ahead of it, and the
// account went past its cap by a round of them (#6958).
//
// The turns a reading has that left it where it last moved to are in it,
// and spent under a point between them, as a usage is told in whole
// points: a point at most is ahead for them, not what a turn is taken to
// spend for each. Counted each at that, the 29 turns read at 41% since one
// took an account from 40% were 29 points ahead of it, and it was held at
// 41% of its 70% cap (gakiclin1 on X).
func (s *turnSpend) estimate(used float64, turns laneTurns) turnEstimate {
	s.note(used, min(turns.read, turns.back))
	g := s.guess()
	ahead := g*float64(turns.out+max(turns.back-s.read, 0)) + min(g*float64(s.read-s.turns), 1)
	// Charging a guess for this turn could keep the account from
	// ever making the call that tells us its cost.
	return turnEstimate{ahead: ahead, own: min(s.per, nearCapPoints)}
}

func (s *turnSpend) note(used float64, read int) {
	read = max(read, s.read)
	switch {
	case !s.known:
		s.used, s.turns, s.known = used, read, true
	case used < s.used:
		s.used, s.turns, s.renewed = used, read, true
	case used > s.used:
		n := read - s.turns
		if n <= 0 {
			// moved by turns not counted read yet (a reading taken
			// again, its readThrough still to come): the rise waits for
			// them, or it would be learned of no turn
			break
		}
		// Flat whole-percent readings hide less than one point between
		// them. A larger rise that the newly covered turns can explain
		// belongs to those turns alone (TestCapOverrunUnevenTurns).
		rise := used - s.used
		if added := read - s.read; rise > 1 && rise <= float64(added)*maxTurnSpend {
			n = added
		}
		per := min(rise/float64(n), maxTurnSpend)
		if s.learned && !s.renewed {
			per = max(s.per, per)
		}
		s.per, s.learned, s.renewed = per, true, false
		s.used, s.turns = used, read
	}
	s.read = read
}

// guess is what a turn not in a reading yet is taken to spend: what was
// learned; with nothing learned, a few points (nearCapPoints) while no
// turn has been read since the usage was first known, as a turn of a big
// model on a small plan spends, and under a point among those read that
// didn't move it, as a usage is told in whole points.
func (s turnSpend) guess() float64 {
	if s.learned {
		return s.per
	}
	if n := s.read - s.turns; n > 0 {
		return min(nearCapPoints, 1/float64(n))
	}
	return nearCapPoints
}

// userCapped says whether c's account has a usage limit the user set on it
// (a share of its windows, or an amount): not a pace alone, which keeps
// it to no turn at a time, and not only a Codex account set not
// to spend its credits, which holds it at 100% of a window and sets no
// limit of the user's own. A turn near that alone, with no other account
// or member to go to, is sent and not made to wait for the one before it
// (tmr11235 on X: one account at 95%, no cap, queued).
func userCapped(c *candidate) bool {
	a := c.p.Account
	return a != nil && c.p.CapsOf(a.User).HoldsAt()
}

func (s *Server) refreshNearCap(ctx context.Context, c *candidate, used, ahead float64, waited bool) {
	who := c.who()
	turns := s.lanes.turnsOf(who)
	if nearCapAgain(ctx, c, used, ahead, waited, turns.ended, turns.back > turns.read) {
		s.lanes.readThrough(who, turns.back)
	}
}

// nearCapAgain reads the usage of c's account, near its cap and at used
// as its turn was planned (ahead of it what turns not read yet spend),
// again before the turn goes, waiting at most carefulWait: when a turn on
// it came back since it was last read (ended), as a reply tells what was
// used as it begins, without its own turn, and what that turn spent is in
// no reading yet; when turns came back that no reading is known to have
// (unread), though one came back since the last of them, as magpie reads
// one every minute it is asked: left so, those turns stayed ahead of it
// and of every reading after, and an account held by them stayed held
// till its window renewed (#7877). Such a reading isn't taken to have
// them, as it is dated when it came back (loginUsageEntry's at), and one
// asked before the last turn was spent at the vendor hasn't it: counted
// as read, that turn was taken to have spent nothing, and a four-point
// turn went at 88% of a 90% cap (TestCapOverrunAfterAFailedRead at -cpu
// 1; TestNearCapReadAskedBeforeATurnEnded).
// And when this turn waited for the one before it and nothing has told
// the account's usage since (the reply before it said nothing of it). It
// says whether it read it well: the reading then has every turn come back
// before it.
func nearCapAgain(ctx context.Context, c *candidate, used, ahead float64, waited bool, ended time.Time, unread bool) bool {
	now, ok := nearCapOf(c, time.Now(), nearCapPoints+ahead)
	if !ok {
		return false // renewed
	}
	a := c.p.Account
	at, _, read := usageRead(a.UsageAgent(), a.User)
	spent := !ended.IsZero() && (!read || ended.After(at))
	if !spent && !unread && !(waited && now == used) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, carefulWait)
	defer cancel()
	if !readUsageNow(ctx, a.UsageAgent(), a.User) {
		return false
	}
	// a read that came back failed kept the reading before it, which
	// hasn't the turns come back since: counted as read, they were taken
	// to have spent nothing, and an eighth four-point turn went at 88% of
	// a 90% cap (#9137)
	_, failed, _ := usageRead(a.UsageAgent(), a.User)
	return !failed
}

// nearCapHeld is how c's account is held as its turn goes, near its cap
// and every turn out on it back: at its cap, or short of it by what one
// turn there is taken to spend (turnSpend.estimate), and what turns come back
// no reading has yet will. A turn let in a point under its cap spent
// three or four of a small plan's five hours on its own (yalifesign on
// X: capped at 90%, used to 100%), so the account stops short of the
// cap by the most a turn spent there, not past it by that much.
func (s *Server) nearCapHeld(t *capTurn, now time.Time) *capHold {
	c := t.candidate
	who := c.who()
	h := s.lanes.history(who)
	h.check.Lock()
	defer h.check.Unlock()
	held, reading := checkAccountCap(&c.p, &c.p, c.model, now)
	if held != nil {
		return held
	}
	if reading.limits.HoldsAt() {
		used, _ := reading.allowance.For(reading.model, now)
		cost := h.spend.estimate(used, t.otherTurns(&s.lanes, who))
		if held := reading.withTurn(c.p.Account, cost, now); held != nil {
			return held
		}
	}
	t.reserve(&s.lanes, who)
	return nil
}

func (r capReading) withTurn(a *provider.Account, cost turnEstimate, now time.Time) *capHold {
	total := cost.own + cost.ahead
	if total <= 0 {
		return nil
	}
	h := r.allowance.CapHeldWithin(r.model, r.limits, total, now)
	if h == nil {
		return nil
	}
	held := capHoldOf(h, a, r.limits)
	held.turn, held.ahead = total, cost.ahead
	return held
}

// phaseQueue is the phase of a request that waits, before any try is begun,
// for the turn of an account near its usage cap: its route says it too
// (Route.Phase), so the Routing page says queued, not routing.
const phaseQueue = "queue"

// showQueued marks ctx's request as waiting for a turn, on its route tr as
// well, and answers the func that takes the mark off.
func (s *Server) showQueued(ctx context.Context, tr *Route, c *candidate, waited *time.Duration) (stop func()) {
	restore := noteWait(ctx, phaseQueue)
	s.trace.update(tr, func(t *Route) { t.queueFor(c) })
	start := time.Now()
	return func() {
		*waited += time.Since(start)
		restore()
		s.trace.update(tr, (*Route).leaveQueue)
	}
}
