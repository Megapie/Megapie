package gateway

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"time"
)

// A routeWalk owns the order of a single request. The planned order stays
// available for the trace and for affinity even when a try changes the rest.
type routeWalk struct {
	queue             routeQueue
	emptied           map[string]map[string]bool
	retries           retryWindow
	choices           []candidate
	next              int
	strict, brief     []candidate
	unlisted, small   []candidate
	unlistedW, smallW []Weighed
	busy              []busyTry
}

func (w *routeWalk) more() bool { return w.next < len(w.choices) }

func (w *routeWalk) take() (int, candidate) {
	i := w.next
	w.next++
	return i, w.choices[i]
}

func (w *routeWalk) left() []candidate { return w.choices[w.next:] }

func (w *routeWalk) retry() { w.next-- }

func (w *routeWalk) replace(left []candidate) {
	w.choices = append(slices.Clip(w.choices[:w.next]), left...)
}

func (w *routeWalk) giveWay(i, to int, c *candidate) {
	w.choices = movedTo(w.choices, i, to, c)
	w.retry()
}

func (w *routeWalk) releaseStrict(left []candidate) {
	w.replace(left)
	w.strict = nil
}

func (w *routeWalk) preferFree(s *Server, i int, c *candidate, busyAt int) bool {
	if busyAt > i {
		w.choices = movedTo(w.choices, busyAt, i, &w.choices[busyAt])
		w.retry()
		return true
	}
	if j := s.laneMate(w.choices, i, w.queue.group, w.queue.gaveWay); j > i {
		w.queue.gaveWay[c.laneSeat()] = true
		w.giveWay(i, j, c)
		return true
	}
	return false
}

// A mixed group can be held when its other members are timed out of
// allowance, overloaded or confirmed unable to serve the model. Keep the
// first member's answer and the earliest time any member can serve again.
type routeHold struct {
	first                                         Rest
	back                                          time.Time
	all, quota, timed, overload, unserved, credit bool
}

func holdsFor(cs []candidate) routeHold {
	var h routeHold
	now := time.Now()
	allQuota, allTimed, overloaded, unserved := true, true, false, false
	for i := range cs {
		c := &cs[i]
		r, ok := c.resting()
		if i == 0 {
			h.first = r
		}
		at := r.asksAt(now)
		if !ok || r.there || !now.Before(at) {
			return h
		}
		out := r.Why == failQuota || r.Why == failCredit
		timed, over, missing := vendorTimed(r), overloadRested(r), unservedRested(r)
		if !out && !timed && !over && !missing {
			return h
		}
		credit := accountCredit(c, r)
		quota := out && r.said != "" && quotaStatus(r.Status) && (c.p.Account == nil || monthlyAccountHeld(c, r) || credit)
		if i == 0 {
			h.back = at
			h.quota, h.timed, h.overload, h.unserved, h.credit = quota, timed, over, missing, credit
		} else if at.Before(h.back) {
			h.back = at
		}
		allQuota = allQuota && quota
		allTimed = allTimed && timed
		overloaded = overloaded || over
		unserved = unserved || missing
	}
	h.all = len(cs) > 0 && (allQuota || allTimed || overloaded || unserved)
	return h
}

func (w *routeWalk) resting(c *candidate, probed bool) (routeHold, string) {
	h := holdsFor(w.choices[w.next-1:])
	if w.more() {
		if h.all {
			w.replace(nil)
		} else if h.timed && h.first.Key == c.restKey() {
			now := time.Now()
			return h, "resting until " + heldClock(h.first.asksAt(now), now)
		}
	}
	if probed {
		noteAskedResting(c)
	}
	if !w.more() {
		return h, ""
	}
	switch {
	case h.overload:
		return h, "overloaded, resting"
	case h.unserved:
		return h, "model not served, resting"
	case h.credit:
		return h, "out of credit, resting"
	case h.first.leftOut():
		return h, "turned away by its vendor, resting"
	}
	return h, ""
}

func (c *candidate) sameModelAs(other *candidate) bool {
	return c.p.ID == other.p.ID && c.model == other.model
}

func (w *routeWalk) dropPending(drop func(*candidate) bool) {
	if kept, _ := dropCands(w.left(), nil, drop); len(kept) != len(w.left()) {
		w.replace(kept)
	}
	w.busy = slices.DeleteFunc(w.busy, func(b busyTry) bool { return drop(&b.c) })
}

func (w *routeWalk) dropBackend(drop func(*candidate) bool) {
	w.dropPending(drop)
	w.small, w.smallW = dropCands(w.small, w.smallW, drop)
}

func (w *routeWalk) dropEverywhere(drop func(*candidate) bool) {
	w.dropBackend(drop)
	w.strict, _ = dropCands(w.strict, nil, drop)
	w.brief, _ = dropCands(w.brief, nil, drop)
	w.unlisted, w.unlistedW = dropCands(w.unlisted, w.unlistedW, drop)
}

func (w *routeWalk) retryBrief(busy bool) bool {
	m, more := nextBrief(w.brief, busy)
	if m == nil {
		return false
	}
	w.choices, w.brief = withLast(w.choices, m), more
	return true
}

type heldRouteReply struct {
	member                      *candidate
	status                      int
	message, fail               string
	back                        time.Time
	given, overloaded, fromRest bool
	codex                       *Rest
}

func (h *routeHold) reply(c *candidate, conv *xaiHold) *heldRouteReply {
	now := time.Now()
	r := &h.first
	switch {
	case r.Why == failVerify && r.said != "" && now.Before(r.hold):
		return &heldRouteReply{member: c, status: http.StatusForbidden, message: r.said}
	case conv != nil && (conv.c.restKey() == c.restKey() || r.leftOut()):
		return &heldRouteReply{member: &conv.c, given: true, fail: refusalFail(conv.said.note()), status: refusedStatus,
			message: xaiHeldError(&conv.c, conv.xaiMark, conv.all, now), back: conv.until}
	case r.restricted():
		reply := &heldRouteReply{member: c, status: r.Status, message: r.said, fail: r.Why}
		if reply.status < 400 {
			reply.status = http.StatusForbidden
		}
		if r.By == byTurnedAway {
			reply.message, reply.back = heldSaid(*r, now), r.Until
		}
		return reply
	case !h.all:
		return nil
	}
	reply := &heldRouteReply{member: c, status: r.Status, back: h.back, fromRest: true}
	why, said := "out of its allowance", r.said
	switch {
	case h.quota:
	case h.timed:
		said = r.Error
		if r.Why == failRate {
			why = "rate limited"
		}
		if r.out != nil {
			reply.codex = r
		}
	case h.overload:
		why, said, reply.overloaded = "overloaded", r.Error, true
	case h.unserved:
		why = "model not served"
	default:
		return nil
	}
	reply.message = fmt.Sprintf("%s (%s: not asked again before %s)", cmp.Or(said, http.StatusText(r.Status)), why, heldClock(h.back, now))
	return reply
}

func (w *routeWalk) tryAnother(c *candidate, r *routeResult) bool {
	if !w.more() || !r.retryable {
		return false
	}
	switch {
	case r.sessionRequired:
		providerLast(w.left(), c.p.ID)
	case r.incomplete || r.connectionReset:
		return true
	case r.emptyAnswer():
		if w.emptied == nil {
			w.emptied = make(map[string]map[string]bool)
		}
		key := c.p.ID + "\x00" + c.model
		if w.emptied[key] == nil {
			w.emptied[key] = make(map[string]bool)
		}
		w.emptied[key][c.who()] = true
		if len(w.emptied[key]) >= emptyAccounts {
			next, _ := dropCands(w.left(), nil, c.sameModelAs)
			w.replace(next)
		}
		matesLast(w.left(), c)
	default:
		return false
	}
	return w.more()
}
