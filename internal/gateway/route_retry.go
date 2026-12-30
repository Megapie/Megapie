package gateway

import (
	"net/http"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A retry window belongs to one request. A retry of the final account and
// a new round over busy members both consume its configured retry count.
type retryWindow struct {
	patience                    time.Duration
	group, outwaits             bool
	since                       time.Time
	again, rounds, earlyRetries int
	overloads                   map[string]int
}

func retriesFor(g *provider.Group) retryWindow {
	return retryWindow{patience: singlePatience, group: g != nil}
}

func (w *retryWindow) canWait() bool {
	return w.patience > 0 && w.rounds < replanRounds && (w.since.IsZero() || time.Since(w.since) < w.patience)
}

func (w *routeWalk) noteOverload(r *routeResult, c *candidate, held bool) {
	if held {
		r.overloaded, r.overloadSpent = true, true
		return
	}
	if !r.retryable || r.refused || !overloadedFailure(c, r.status, r.header, r.errorText) {
		return
	}
	if w.retries.overloads == nil {
		w.retries.overloads = make(map[string]int)
	}
	id := c.restID()
	w.retries.overloads[id]++
	r.overloaded, r.overloadSpent = true, w.retries.overloads[id] >= overloadAsks
}

func (r *routeResult) rest(s *Server, c *candidate, t *Try) {
	rest := s.restAfterMarked(*c, r.status, r.header, r.errorText, r.sharedPool)
	t.Fail, t.Rest = restFail(rest, r.status, r.errorText), &rest
}

// A provider queue may clear before switching providers. Otherwise
// retry here only if the remaining accounts are all out of allowance.
func (w *routeWalk) beforeNext(c *candidate, r *routeResult, kept *keptAlive, t *Try) (time.Duration, bool) {
	budget := &w.retries
	if !w.more() || !r.retryable || r.protected {
		budget.earlyRetries = 0
		return 0, false
	}
	if r.throttle == provider.ConcurrencyQueue {
		if wait, ok := r.retryInPlace(c, budget.earlyRetries); ok && !kept.tooQuiet(wait) && !kept.outlives(wait) {
			t.Fail = failRate
			budget.earlyRetries++
			return wait, true
		}
	}
	budget.earlyRetries = 0
	if !spentAfter(w.left()) {
		return 0, false
	}
	if r.overloaded {
		w.replace(nil)
		return 0, false
	}
	if r.clientRetries {
		return 0, false
	}
	wait, ok := r.retryInPlace(c, budget.again)
	if ok {
		budget.again++
		t.Fail = r.reason
	}
	return wait, ok
}

func (w *routeWalk) rememberBusy(c *candidate, r *routeResult) {
	if w.retries.patience > 0 && !r.overloadSpent && !askedInFull(r.header) && r.busy {
		w.busy = noteBusy(w.busy, c, r)
		w.retries.outwaits = w.retries.outwaits || !r.clientRetries
	}
}

func (w *routeWalk) retryLast(s *Server, req *http.Request, c *candidate, r *routeResult, kept *keptAlive, first, t *Try) (time.Duration, []candidate, bool) {
	if w.more() || !r.retryable || r.protected || r.refused || r.unserved {
		return 0, nil, false
	}
	budget := &w.retries
	wait, same := r.retryInPlace(c, budget.again)
	if budget.patience > 0 && (r.rules.count < 0 || budget.again+budget.rounds < r.rules.count) {
		if delay, next, ok := w.nextRound(s, req, c, r, same, kept, first, t); ok {
			return delay, next, true
		}
	}
	if !same || r.held || r.reason == failAuth || r.overloaded || r.clientRetries || !budget.since.IsZero() || kept.tooQuiet(wait) || kept.outlives(wait) {
		return 0, nil, false
	}
	budget.again++
	t.Fail = r.reason
	return wait, nil, true
}

func (w *routeWalk) nextRound(s *Server, req *http.Request, c *candidate, r *routeResult, same bool, kept *keptAlive, first, t *Try) (time.Duration, []candidate, bool) {
	budget := &w.retries
	unsigned := r.reason == failAuth || r.unsigned()
	lastSpent := budget.group && len(w.busy) > 0 && !r.busy && (unsigned || r.outOfQuota() && !spentAfter(c.alone()))
	if !lastSpent && (!r.busy || r.reason == failAuth || askedInFull(r.header) && len(w.busy) == 0) {
		return 0, nil, false
	}
	if !budget.group && r.connectionReset {
		return 0, nil, false
	}
	if !budget.outwaits && (r.clientRetries || lastSpent && first.retriedByClient(req)) {
		return 0, nil, false
	}
	if budget.patience <= 0 || len(w.busy) == 0 && same && !r.overloaded {
		return 0, nil, false
	}
	if budget.since.IsZero() {
		budget.since = time.Now()
	}
	if r.overloaded && !r.held && t.Rest == nil {
		r.rest(s, c, t)
	}
	if !lastSpent && !askedInFull(r.header) && !r.overloadSpent {
		w.busy = noteBusy(w.busy, c, r)
	}
	next, wait, ok := replan(w.busy, budget.rounds, budget.since, budget.patience)
	if !ok || kept.tooQuiet(wait) || kept.outlives(wait) {
		return 0, nil, false
	}
	t.Fail = r.reason
	if lastSpent && !unsigned {
		r.rest(s, c, t)
	}
	if budget.group {
		t.Replan, t.Patience = len(next), int(budget.patience/time.Second)
	}
	budget.rounds++
	w.busy = carriedOver(w.busy, next)
	return wait, next, true
}

// A proxy, local network or loop failure leaves the account eligible.
func (r *routeResult) transportFailure(s *Server, c *candidate, t *Try) bool {
	switch {
	case r.reason == failProxy:
		t.Fail = failProxy
	case s.offlineFailure(c, r.status, r.body):
		t.Fail = failOffline
	default:
		return loopedBack(c, r.status) || lanUnreached(c, r.status, r.body)
	}
	return true
}

func (w *routeWalk) finishRest(s *Server, c *candidate, r *routeResult, t *Try) time.Time {
	var back time.Time
	if !w.more() && !r.held && r.retryable {
		prompt := t.Fail == failPrompt
		quota := quotaStatus(r.status) && (c.p.Account == nil || !prompt) && (t.Fail == failQuota || t.Fail == failCredit || r.outOfQuota())
		limited := r.status == http.StatusTooManyRequests && !prompt && r.reason == failRate && r.vendorSaidWhen(r.header, time.Now())
		if quota || limited || t.Rest == nil && (r.overloaded || r.unserved) {
			r.rest(s, c, t)
			if r.unserved && !t.Rest.first {
				back = t.Rest.Until
			}
		}
	}
	if r.header.Get("Retry-After") != "" {
		return time.Time{}
	}
	if (!r.held && r.overloaded) || r.status == http.StatusTooManyRequests {
		back, _ = soonestBack(w.choices[:w.next])
	}
	return back
}
