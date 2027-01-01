package gateway

import (
	"context"
	"errors"
	"slices"
	"time"
)

// A route can change members while it waits. The reservation and the time
// spent waiting travel with the request, before any attempt is recorded.
type routeQueue struct {
	planned            []candidate
	group, checkQuota  bool
	outBehind, gaveWay map[string]bool
	seat               string
	handed             attemptSeat
	began              time.Time
	waited             time.Duration
}

func (s *Server) routeQueue(planned []candidate, group bool) routeQueue {
	return routeQueue{
		planned: planned, group: group,
		outBehind: make(map[string]bool), gaveWay: make(map[string]bool),
	}
}

func (q *routeQueue) close() {
	q.handed.discard()
}

func (q *routeQueue) follow(c *candidate) {
	// A wait belongs to the attempt that eventually gets a seat, even
	// when its member changes. Its elapsed time includes that same wait.
	if q.waited == 0 {
		q.began = time.Now()
	}
	if q.handed.release != nil && q.seat != c.laneSeat() {
		q.handed.discard()
	}
}

func seatRetryAfter(err error) string {
	var limit interface{ retryAfter() string }
	if errors.As(err, &limit) {
		return limit.retryAfter()
	}
	return "1"
}

// An attemptSeat is what a request goes to its key or account with, taken
// in this order: near the account's usage cap its one turn (cap_near.go), the
// slots there, its place in the minute. It waits for each with those before
// it alone, so no two requests wait for each other, and keeps the slots
// while it waits for the minute, so nobody behind it in the line goes first.
// To another key or account it goes with all of them, or stays (waitMate).
type attemptSeat struct {
	turn    tryRelease // tryHolds.near once its try begins
	release seatRelease
	minute  *rpmTicket
}

// The minute goes back first: whoever the slot goes to books its own.
func (a *attemptSeat) discard() {
	a.minute.discard()
	a.release.discard()
	a.turn.release()
	*a = attemptSeat{}
}

// takeSeat waits for c's seat, or takes the whole one another key or
// account has free meanwhile (waitMate) and says errMoved.
func (w *routeWalk) takeSeat(ctx context.Context, s *Server, c *candidate, holds *tryHolds, movable bool) (seat attemptSeat, err error) {
	q := &w.queue
	var move seatMove
	if movable {
		i := w.next - 1
		move = func(held []memberCap) (bool, time.Time) {
			m, there, next := s.waitMate(held, w.choices, i, q.group, q.gaveWay, q.planned, holds != nil)
			if m == nil {
				return false, next
			}
			q.seat, q.handed = m.laneSeat(), there
			q.gaveWay[c.laneSeat()] = true
			w.choices = movedAhead(w.choices, i, m)
			return true, time.Time{}
		}
	}
	seat, q.handed = q.handed, attemptSeat{}
	defer func() {
		if err != nil {
			seat.discard()
		}
	}()
	var d time.Duration
	if seat.release == nil {
		limit := c.p.QueueLimit
		if c.p.NoQueue {
			limit = -1
		}
		seat.release, d, err = s.takeSeat(ctx, c, limit, time.Duration(c.p.QueueWait)*time.Second, move)
		q.waited += d
		if err != nil {
			return seat, err
		}
	}
	if holds != nil {
		holds.planned.release() // its slot counts the turn now
	}
	if seat.minute != nil {
		return seat, nil
	}
	seat.minute, d, err = s.rpms.book(c)
	if err != nil || d == 0 {
		return seat, err
	}
	defer s.lanes.awaitsMinute(c.who())()
	start := time.Now()
	_, err = s.rpms.waitMinute(ctx, seat.minute.place, &s.lanes, move.from(&c.caps))
	q.waited += time.Since(start)
	return seat, err
}

func (w *routeWalk) acquire(ctx context.Context, s *Server, tr *Route, c *candidate, holds *tryHolds, movable bool) (seat attemptSeat, err error) {
	q := &w.queue
	s.trace.update(tr, func(t *Route) { t.queueFor(c) })
	var signedOut bool
	defer func() {
		if err != nil {
			s.trace.update(tr, func(t *Route) {
				t.leaveQueue()
				if signedOut {
					t.Order = saidSignedOut(t.Order, c)
				}
			})
		}
	}()
	if err := ctx.Err(); err != nil {
		return seat, err
	}
	d, err := keySlot(ctx)
	q.waited += d
	if err != nil {
		return seat, err
	}
	seat, err = w.takeSeat(ctx, s, c, holds, movable)
	if err != nil {
		if errors.Is(err, errMoved) {
			signedOut = signedOutNow(c)
		}
		return seat, err
	}
	if now := time.Now(); q.checkQuota && q.waited > 0 && c.quotaUntil(now).After(now) {
		seat.discard()
		ready, _, until := readyGroup(w.choices[w.next-1:], planned{}, now)
		if len(ready) == 0 {
			w.replace(nil)
			return seat, &errGroupSpent{until}
		}
		q.planned, _, _ = readyGroup(q.planned, planned{}, now)
		w.choices = append(slices.Clip(w.choices[:w.next-1]), ready...)
		return seat, errMoved
	}
	if order, out := signedOutLast(w.choices, w.next-1, q.outBehind); out {
		w.choices = order
		seat.discard()
		signedOut = true
		return seat, errMoved
	}
	return seat, nil
}

// A non-chat route has no conversation pin. Prefer an available member
// before waiting and keep the same queue when a waiter changes members.
func (w *routeWalk) nextSeat(ctx context.Context, s *Server, tr *Route) (candidate, attemptSeat, error) {
	q := &w.queue
	for {
		i, c := w.take()
		q.follow(&c)
		if w.more() && q.handed.release == nil && w.preferFree(s, i, &c, -1) {
			continue
		}
		seat, err := w.acquire(ctx, s, tr, &c, nil, len(q.planned) > 1)
		if errors.Is(err, errMoved) {
			w.reconsiderOrder()
			continue
		}
		if err == nil || ctx.Err() != nil || !w.moreQueues(i, &c) {
			return c, seat, err
		}
	}
}

func (w *routeWalk) moreQueues(i int, c *candidate) bool {
	if w.more() {
		w.choices = dropReserves(w.choices, i, c.p.ID)
	}
	return w.more()
}
