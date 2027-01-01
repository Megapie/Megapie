package gateway

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A routing group's member can be held to some requests at once
// (provider.Group.Caps, sloceanxc on X): a cap of the group's on that
// member, whichever key or account serves it. Each is a lane of its own
// in the gateway's lanes, beside the keys' and accounts' (concurrency.go),
// keyed by the group and the member as the group spells it, so every
// request through the group to it counts, whichever group it was asked
// for through. A request takes a slot of each member lane it is under, the
// group asked for's first, then its key's or account's: one full is
// passed over (laneMate, ready) for the next candidate in the group's
// order with room, and, all full, it waits in the full one's queue,
// bounded by its provider's QueueLimit, QueueWait and NoQueue as a full
// account's is, moved the moment another has room (waitMate).

// memberCap is a group's cap on one of its members: its lane, and how
// many it lets be out at once.
type memberCap struct {
	key   string
	limit int
}

// memberLane is the lane of group gid's cap on member id: named under
// GroupPrefix, which no key or account is, so Lanes leaves it out.
func memberLane(gid, id string) string { return provider.GroupPrefix + gid + " " + id }

// memberCaps is the group's cap on its member m, none when it has none.
func memberCaps(g provider.Group, m provider.Member) []memberCap {
	if n := g.MemberCap(m.ID); n > 0 {
		return []memberCap{{key: memberLane(g.ID, m.ID), limit: n}}
	}
	return nil
}

// laneSeat is c's lanes as one: its key's or account's, and its members'
// caps. Two candidates in one seat stand or fall together for a slot:
// those of one account in two members capped apart don't.
func (c *candidate) laneSeat() string {
	if len(c.caps) == 0 {
		return c.who()
	}
	var b strings.Builder
	b.WriteString(c.who())
	for _, mc := range c.caps {
		b.WriteString("\x00")
		b.WriteString(mc.key)
	}
	return b.String()
}

func (l *lanes) seatFree(caps []memberCap, who string, limit int) bool {
	if limit <= 0 && len(caps) == 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.m[who].free(limit) {
		return false
	}
	for _, mc := range caps {
		if !l.m[mc.key].free(mc.limit) {
			return false
		}
	}
	return true
}

// errMemberFull is a request turned away by a member's cap's queue: full,
// or waited out (errQueueFull, errQueueWait, which it wraps).
type errMemberFull struct {
	limit int
	err   error
}

func (e *errMemberFull) Error() string { return e.err.Error() }
func (e *errMemberFull) Unwrap() error { return e.err }

// An account change can keep the member slots already held on the
// way to it. Two paths can also meet again in the same inner group.
func capsExcept(caps, held []memberCap) []memberCap {
	if len(held) == 0 {
		return caps
	}
	return lessThose(caps, func(mc *memberCap) bool {
		return someOf(held, func(h *memberCap) bool { return h.key == mc.key })
	})
}

// seatMove takes a whole seat elsewhere for a request that has the member
// slots held, or says when to look again.
type seatMove func(held []memberCap) (moved bool, next time.Time)

// from is m of a request whose member slots are those in held by then.
func (m seatMove) from(held *[]memberCap) func() (bool, time.Time) {
	if m == nil {
		return nil
	}
	return func() (bool, time.Time) { return m(*held) }
}

// A queued request takes the member slots in order, then the account. On a
// move the new seat has its own place in a slot both need, taken before
// this one gives its back (takeAvailable).
func (s *Server) takeSeat(ctx context.Context, c *candidate, queue int, wait time.Duration, move seatMove) (release seatRelease, waited time.Duration, err error) {
	who := c.who()
	if queue < 0 {
		ln, err := s.lanes.takeAvailable(c.caps, nil, who, c.p.LaneLimit(), nil)
		if err != nil {
			return nil, 0, err
		}
		return s.lanes.releaser(who, ln, c.caps), 0, nil
	}
	var held []memberCap
	probe := move.from(&held)
	if len(c.caps) == 0 {
		return s.lanes.take(ctx, who, c.p.LaneLimit(), queue, wait, probe)
	}
	take := func(key string, limit int) (*lane, error) {
		left := wait
		if wait > 0 {
			left = max(wait-waited, time.Millisecond)
		}
		ln, w, err := s.lanes.takeSlot(ctx, key, limit, queue, left, probe)
		waited += w
		return ln, err
	}
	for i, mc := range c.caps {
		if _, err := take(mc.key, mc.limit); err != nil {
			s.lanes.undo(who, nil, held)
			if errors.Is(err, errQueueFull) || errors.Is(err, errQueueWait) {
				err = &errMemberFull{limit: mc.limit, err: err}
			}
			return nil, waited, err
		}
		held = c.caps[:i+1]
	}
	own, err := take(who, c.p.LaneLimit())
	if err != nil {
		s.lanes.undo(who, nil, held)
		return nil, waited, err
	}
	return s.lanes.releaser(who, own, c.caps), waited, nil
}

// A request that cannot wait takes the whole seat or none of it.
// Giving back a partial seat would signal every waiting request,
// including the one checking this seat, to check again immediately.
// The slots in owned are the request's already. rest, when given, takes
// what else it needs once every slot is free, and says whether it could.
func (l *lanes) takeAvailable(caps, owned []memberCap, who string, limit int, rest func() bool) (*lane, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, mc := range capsExcept(caps, owned) {
		if !l.roomLocked(mc.key, mc.limit) {
			return nil, &errMemberFull{limit: mc.limit, err: errQueueFull}
		}
	}
	if !l.roomLocked(who, limit) || rest != nil && !rest() {
		return nil, errQueueFull
	}
	for _, mc := range caps {
		l.enterLocked(mc.key, mc.limit)
	}
	return l.enterLocked(who, limit), nil
}

// memberFullMessage tells the agent why its request was turned away by
// a member's cap's queue: full, or waited out.
func memberFullMessage(c *candidate, label string, e *errMemberFull, queued int64) string {
	if errors.Is(e.err, errQueueFull) && c.p.NoQueue {
		return fmt.Sprintf("%s: its routing group lets it have %d at once, all in use, and its provider is set to queue none; try again shortly", label, e.limit)
	}
	if errors.Is(e.err, errQueueFull) {
		return fmt.Sprintf("%s: its routing group lets it have %d at once, all in use, and its queue is full (%d waiting); try again shortly", label, e.limit, c.p.QueueLimit)
	}
	return fmt.Sprintf("%s: its routing group lets it have %d at once, and this one waited %.1fs for a free slot, as long as it may (%ds); try again shortly", label, e.limit, float64(queued)/1000, c.p.QueueWait)
}
