package gateway

import (
	"context"
	"errors"
	"time"
)

// A route can change members while it waits. The reservation and the time
// spent waiting travel with the request, before any attempt is recorded.
type routeQueue struct {
	planned            []candidate
	group              bool
	outBehind, gaveWay map[string]bool
	asker              backAsker
	seat               string
	handed             seatRelease
	began              time.Time
	waited             time.Duration
}

func (s *Server) routeQueue(planned []candidate, group bool) routeQueue {
	return routeQueue{
		planned: planned, group: group,
		outBehind: make(map[string]bool), gaveWay: make(map[string]bool),
		asker: backAsker{wake: s.lanes.signal},
	}
}

func (q *routeQueue) close() {
	q.asker.let()
	q.handed.discard()
}

func (q *routeQueue) follow(c *candidate) {
	// A wait belongs to the attempt that eventually gets a seat, even
	// when its member changes. Its elapsed time includes that same wait.
	if q.waited == 0 {
		q.began = time.Now()
	}
	if q.handed != nil && q.seat != c.laneSeat() {
		q.handed.discard()
	}
}

// Only one request probes an account coming out of a rest. Others
// move on to a different account or wait for that probe to answer.
func (w *routeWalk) waitProbe(ctx context.Context, s *Server, tr *Route, c *candidate, other *backAsk) (passed bool, err error) {
	q := &w.queue
	if cs, ok := q.asker.goOn(w.choices, w.next-1); ok {
		w.choices = cs
		w.retry()
		return true, nil
	}
	stop := s.showQueued(ctx, tr, c, &q.waited)
	defer stop()
	w.retry()
	return false, q.asker.wait(ctx, other)
}

func seatRetryAfter(err error) string {
	var rpm *errRPM
	if errors.As(err, &rpm) {
		return rpm.retryAfter()
	}
	return "1"
}

type attemptSeat struct {
	release seatRelease
	minute  *rpmTicket
}

func (w *routeWalk) takeSeat(ctx context.Context, s *Server, c *candidate, movable bool) (attemptSeat, error) {
	q := &w.queue
	var move seatMove
	if movable {
		i := w.next - 1
		move = func(held []memberCap) (*candidate, time.Time) {
			m, rel, next := s.waitMate(held, w.choices, i, q.group, q.gaveWay, q.planned, &q.asker)
			if m == nil {
				return nil, next
			}
			q.seat, q.handed = m.laneSeat(), rel
			q.gaveWay[c.laneSeat()] = true
			w.choices = movedAhead(w.choices, i, m)
			return m, time.Time{}
		}
	}
	limit := c.p.QueueLimit
	if c.p.NoQueue {
		limit = -1
	}
	wait := time.Duration(c.p.QueueWait) * time.Second
	for {
		slot := q.handed
		q.handed = nil
		if slot == nil {
			var d time.Duration
			var err error
			slot, d, err = s.takeSeat(ctx, c, limit, wait, move)
			q.waited += d
			if err != nil {
				return attemptSeat{}, err
			}
		}
		minute, delay, err := s.rpms.book(c)
		if err == nil && delay == 0 {
			return attemptSeat{slot, minute}, nil
		}
		slot.discard()
		if err != nil {
			return attemptSeat{}, err
		}
		start := time.Now()
		err = waitMinute(ctx, delay, &s.lanes, move)
		q.waited += time.Since(start)
		if err != nil {
			minute.discard()
			return attemptSeat{}, err
		}
		// A reservation is for this instant. A slot taken in the
		// meantime means we must queue again without counting a send.
		if free, err := s.lanes.takeAvailable(c.caps, c.who(), c.p.LaneLimit()); err == nil {
			return attemptSeat{s.lanes.releaser(c.who(), free, c.caps), minute}, nil
		}
		minute.discard()
	}
}

// Recheck the account after waiting. Its sign-in, its rest and the request
// asking whether it is back can all change while the slot is full.
func (w *routeWalk) reconsider(c *candidate, wasRefused bool) (again, signedOut bool) {
	i := w.next - 1
	q := &w.queue
	if cs, out := signedOutLast(w.choices, i, q.outBehind); out {
		w.choices = cs
		return true, true
	}
	if !wasRefused && refusalRests(c) {
		w.choices, _ = q.asker.goOn(w.choices, i)
		return true, false
	}
	return q.asker.take(c) != nil, false
}

func (w *routeWalk) acquire(ctx context.Context, s *Server, tr *Route, c *candidate, holds *tryHolds, movable, wasRefused bool) (seat attemptSeat, err error) {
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
	seat, err = w.takeSeat(ctx, s, c, movable)
	if err != nil {
		if errors.Is(err, errMoved) {
			signedOut = signedOutNow(c)
		}
		return seat, err
	}
	if holds != nil {
		holds.planned.release()
	}
	if again, out := w.reconsider(c, wasRefused); again {
		seat.minute.discard()
		seat.release.discard()
		signedOut = out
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
		if other := q.asker.take(&c); other != nil {
			if _, err := w.waitProbe(ctx, s, tr, &c, other); err != nil {
				return c, attemptSeat{}, err
			}
			continue
		}
		if w.more() && q.handed == nil && w.preferFree(s, i, &c, -1) {
			continue
		}
		seat, err := w.acquire(ctx, s, tr, &c, nil, len(q.planned) > 1, refusalRests(&c))
		if errors.Is(err, errMoved) {
			w.retry()
			continue
		}
		if err == nil || ctx.Err() != nil || !w.more() {
			return c, seat, err
		}
		w.choices = dropReserves(w.choices, i, c.p.ID)
		if !w.more() {
			return c, seat, err
		}
	}
}
