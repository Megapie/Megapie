package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// A System One, image, video start, embedding, rerank or audio request owns one
// usage row. Polls and downloads belong to the original video generation.
type sideRoute struct {
	s         *Server
	r         *http.Request
	tr        *Route
	call      *Call
	tries     int
	dispatch  time.Duration
	wire      string
	heard     heardHeaders
	after     string
	skipped   []string
	members   []provider.Member
	walk      *routeWalk
	operation string
	maySwitch bool
	refusal   *sideRefusal
}

type sideRequest struct {
	p                      provider.Provider
	model, kind, operation string
	group                  provider.Group
	members                []provider.Member
	decides, audio         bool
}

// A member's account selection and caps belong to the plan. Do not
// resolve the provider's keys a second time when sending the request.
func (s *Server) planSide(w http.ResponseWriter, r *http.Request, call *Call, req sideRequest) *sideRoute {
	asked, p, model := call.Model, req.p, req.model
	g, ms := req.group, req.members
	group := g.ID != ""
	if group {

		r = heldByGroup(r, g)
	}
	refuse := func(code int, msg string) *sideRoute {
		call.Status, call.Error, call.Millis, call.refused = code, msg, time.Since(call.Time).Milliseconds(), true
		writeError(w, provider.Chat, code, msg)
		s.record(*call)
		logTurnedAway(r, call, model, req.operation)
		return nil
	}
	who, held := keyHolds(r)
	if group && !groupGiven(r, who, held, g, ms) {
		if who.BarredFromGroup(&g) {
			return refuse(http.StatusForbidden, groupKeysError(who, g))
		}
		return refuse(keyGroupRefusal(w, who, asked, ms))
	}
	if !group && held && !who.AllowsModel(&p, model) {
		return refuse(keyModelRefusal(w, who, &p, model, asked))
	}
	var ref *GroupRef
	var cs []candidate
	pl := planned{media: !req.decides, decides: req.decides, making: req.kind == provider.KindImage || req.kind == provider.KindVideo}
	if group {
		if pl.decides {
			var status int
			var msg string
			ms, status, msg = decisionMembers(g, ms, req.audio)
			if status != 0 {
				return refuse(status, msg)
			}
		} else {
			if pl.making {
				makes := drawsModel
				if req.kind == provider.KindVideo {
					makes = servesKind(req.kind)
				}
				if slices.ContainsFunc(ms, func(m provider.Member) bool { return makes(m.Provider, m.Model) }) {
					ms = slices.DeleteFunc(slices.Clone(ms), func(m provider.Member) bool { return !makes(m.Provider, m.Model) })
				}
			}
		}
		ref = groupRef(g, ms)
		if held {
			allowed := who.AllowedMembers(&g, ms)
			if len(allowed) == 0 {
				return refuse(keyGroupRefusal(w, who, asked, ms))
			}
			ms = allowed
		}
		if key, held := accountHolds(r); held {
			pl.accounts = &key
		}
		cs, pl = planGroupFor(g, ms, provider.Chat, pl)
		if len(cs) == 0 {
			if slices.ContainsFunc(pl.left, func(w Weighed) bool { return w.HeldBy != "" }) {
				return refuse(http.StatusForbidden, groupsHeldError(refusalNames(access.Caller(r.Context())), asked, pl.left))
			}
			if code, msg := pl.keysRefused(w, r, asked); code != 0 {
				return refuse(code, msg)
			}
			if pl.decides {
				return refuse(http.StatusServiceUnavailable, fmt.Sprintf("no key or account of the group %s's decision models may serve them now", g.Name))
			}
			return refuse(http.StatusForbidden, barredError(asked, pl.left))
		}
	} else {
		if pl.decides && req.audio && !(systemOneTarget{p, model}).takesAudio() {
			return refuse(http.StatusBadRequest, noAudioError(asked))
		}
		ms = []provider.Member{{Provider: p, Model: model}}
		var code int
		var msg string
		cs, pl, code, msg = s.onKeys(w, r, p, model, asked, pl)
		if code != 0 {
			return refuse(code, msg)
		}
	}
	cs, pl, staysHere := notElsewhere(r.Context(), cs, pl)
	if len(cs) == 0 {
		return refuse(http.StatusForbidden, provider.LocalFolderError(staysHere[0].p, asked))
	}
	if req.kind == catalog.ServesEmbedding && len(cs) > 1 && r.Header.Get(AccountHeader) == "" {
		incompatible := func(c *candidate) bool {
			return !c.p.IsVertex() && embeddingProtocolRestricted(c.p.KeyProtocol) && c.p.OpenAIBase() == ""
		}
		if someOf(cs, func(c *candidate) bool { return !incompatible(c) }) {
			cs, pl = candsWithout(cs, pl, incompatible)
		}
	}
	maySwitch := group && (provider.IsGroupRef(asked) || g.ID != provider.KindGroupID(req.kind, model))
	sr := &sideRoute{s: s, r: r, call: call, skipped: passedOver(staysHere), members: ms, operation: req.operation, maySwitch: maySwitch}
	if denial := sr.begin(w, cs, pl, ref, nil); denial != nil {
		return refuse(denial.status, denial.message)
	}
	return sr
}

func (sr *sideRoute) begin(w http.ResponseWriter, cs []candidate, pl planned, ref *GroupRef, body []byte) *modelRefusal {
	s, r, call := sr.s, sr.r, sr.call
	pin := strings.TrimSpace(r.Header.Get(AccountHeader))
	if pin != "" {
		var status int
		var msg string
		cs, pl, status, msg = pinTo(pin, cs, pl, call.From, false, pinScopeOf(r))
		if status != 0 {
			return &modelRefusal{status, "account not available", msg}
		}
	}
	sr.maySwitch = sr.maySwitch && pin == "" && !boundRequest(r, body)
	if sr.maySwitch {
		var until time.Time
		cs, pl, until = readyGroup(cs, pl, time.Now())
		if len(cs) == 0 {
			retryAfterOn(w, time.Until(until))
			return &modelRefusal{429, groupSpent, groupSpent}
		}
	}
	if call.Kind == "web_search" {
		searches := func(c *candidate) bool {
			return (c.p.Account != nil && c.p.Account.Agent == "codex") || upstreamSearches(c.p)
		}
		if !searches(&cs[0]) {
			const msg = "no connected provider supports native web search for this model"
			return &modelRefusal{http.StatusBadGateway, msg, msg}
		}
		cs, pl = candsWithout(cs, pl, func(c *candidate) bool { return !searches(c) })
	}
	sr.tr = s.trace.beginFor(r, Route{Time: call.Time, Agent: call.Agent, Model: call.Model, Provider: cs[0].p.ID,
		Group: ref, Media: pl.media, Session: sessionOf(r.Header), Order: pl.order, Left: pl.left, Archive: call.archiveName()})
	call.Route = sr.tr.ID
	sr.walk = s.sideWalk(cs, ref != nil)
	sr.walk.queue.checkQuota = sr.maySwitch
	return nil
}

type sideReply[T any] struct {
	sentModel string
	value     T
	status    int
	err       error
	fail      string
	rest      *Rest
}

type sideRefusal struct {
	status int
	header http.Header
	body   []byte
}

type sideAttempt struct {
	route   *sideRoute
	member  *candidate
	minute  *rpmTicket
	try     Try
	once    sync.Once
	sent    bool
	sends   atomic.Int32
	refusal *sideRefusal
}

type sideAttemptKey struct{}

// The minute belongs to the model request. A configuration lookup or
// signing call made while preparing it must not redeem its reservation.
// Parallel pictures on one account share a try.
func (s *Server) dispatchSide(ctx context.Context, p *provider.Provider) context.Context {
	a, _ := ctx.Value(sideAttemptKey{}).(*sideAttempt)
	if a == nil {
		return s.metered(ctx, *p, "")
	}
	a.sends.Add(1)
	a.once.Do(func() {
		a.sent = true
		sr := a.route
		sr.dispatch = time.Since(sr.call.Time)
		sr.heard.put(nil)
		sr.s.trace.update(sr.tr, func(t *Route) { t.startTry(a.member, &a.try) })
	})
	return a.minute.attach(ctx)
}

func (s *Server) sendSide(p *provider.Provider, req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	res, err := p.Transport(s.client).Do(req.WithContext(s.dispatchSide(req.Context(), p)))
	if err != nil || res.StatusCode < 400 {
		return res, err
	}
	a, _ := req.Context().Value(sideAttemptKey{}).(*sideAttempt)
	if a == nil || a.sends.Load() != 1 {
		return res, nil
	}
	b, err := readErrorBody(res.Body)
	if err != nil {
		b, _ = json.Marshal(map[string]any{"error": map[string]string{"message": p.MaskError(err.Error())}})
		res.Header.Set("Content-Type", "application/json")
		res.ContentLength = int64(len(b))
	}
	res.Body = readCloser{Reader: bytes.NewReader(b), Closer: res.Body}
	a.refusal = &sideRefusal{res.StatusCode, res.Header.Clone(), b}
	return res, nil
}

func (a *sideAttempt) release(seat seatRelease) {
	if a.sent {
		seat.finish()
	} else {
		a.minute.discard()
		seat.discard()
	}
}

func (a *sideAttempt) finish(status int, err error, fail string, rest *Rest) {
	t := &a.try
	t.Done, t.Status, t.Millis, t.Fail, t.Rest = true, status, time.Since(t.Start).Milliseconds(), fail, rest
	if err != nil {
		t.Error = err.Error()
		if usage.CanceledBy(status, t.Error) {
			t.Fail = failCanceled
		} else if fail == "" {
			if mediaRefused(status, err) {
				t.Fail = failRefused
			} else {
				t.Fail = failure(status, []byte(t.Error))
			}
		}
	}
	a.route.s.trace.finishTry(a.route.tr, t)
}

func (s *Server) sideWalk(cs []candidate, group bool) *routeWalk {
	return &routeWalk{queue: s.routeQueue(cs, group), choices: cs}
}

func askSide[T any](ctx context.Context, sr *sideRoute, ask func(context.Context, *candidate) sideReply[T]) (last candidate, reply sideReply[T]) {
	s := sr.s
	walk := sr.walk
	q := &walk.queue
	defer q.close()
	for walk.more() {
		c, seat, err := walk.nextSeat(ctx, s, sr.tr)
		if err != nil {
			if sr.tries == 0 {
				last = c
			}
			switch ctx.Err() {
			case context.DeadlineExceeded:
				reply = sideReply[T]{status: http.StatusGatewayTimeout, err: context.Cause(ctx)}
			case context.Canceled:
				status, msg := canceled(ctx)
				reply = sideReply[T]{status: status, err: errors.New(msg)}
			default:
				if sr.tries == 0 {
					sr.after = seatRetryAfter(err)
					reply = sideReply[T]{status: http.StatusTooManyRequests, err: errors.New(laneMessage(ctx, &c, err, q.waited.Milliseconds()))}
				}
			}
			break
		}
		a := sideAttempt{route: sr, member: &c, minute: seat.minute, try: Try{Start: q.began, Queued: q.waited.Milliseconds()}}
		got := func() sideReply[T] {
			defer a.release(seat.release)
			ctx := context.WithValue(ctx, sideAttemptKey{}, &a)
			if sr.operation != "" {
				ctx = withReplySink(ctx, c.p.ID, sr.heard.put)
			}
			return ask(ctx, &c)
		}()
		if sr.r != nil {
			got.status, got.err = agentLeft(sr.r, got.status, got.err)
		}
		var next *candidate
		if a.sent {
			sr.refusal = nil
			if f := a.refusal; f != nil && f.status == got.status && a.sends.Load() == 1 {
				sr.refusal = f
				if sr.maySwitch && got.err != nil && ctx.Err() == nil {
					if quota := c.p.ExhaustedAccountQuota(got.status, f.header, f.body, time.Now()); quota != nil {
						got.fail, got.rest = failQuota, c.rememberQuota(quota.ResetsAt)
						if sr.tries == 0 {
							next = quotaMate(&c, walk.left(), time.Now())
						}
					}
				}
				f.body = clientErrorBody(&c.p, f.body)
			}
			if got.sentModel != c.model {
				a.try.Wire = got.sentModel
			}
			sr.wire = a.try.Wire
			a.finish(got.status, got.err, got.fail, got.rest)
			q.waited = 0
			if sr.tries > 0 && reply.err != nil {
				sr.skipped = append(sr.skipped, last.p.ID+"/"+last.model+": "+reply.err.Error())
			}
			sr.tries++
		} else {
			s.trace.update(sr.tr, (*Route).leaveQueue)
		}
		if a.sent || sr.tries == 0 {
			last, reply = c, got
		}
		if next == nil {
			break
		}
		walk.replace(next.alone())
		q.planned = walk.left()
	}
	call := sr.call
	call.Status, call.Millis, call.Fallback = reply.status, time.Since(call.Time).Milliseconds(), strings.Join(sr.skipped, "; ")
	if reply.err != nil {
		call.Error = reply.err.Error()
	}
	return last, reply
}

func (sr *sideRoute) writeError(w http.ResponseWriter) {
	if f := sr.refusal; f != nil && f.status == sr.call.Status {
		copyErrorHeaders(w.Header(), f.header)
		if ct := f.header.Get("Content-Type"); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(f.status)
		w.Write(f.body)
		return
	}
	if sr.after != "" {
		w.Header().Set("Retry-After", sr.after)
	}
	msg := sr.call.Error
	if sr.call.Fallback != "" {
		msg += " (tried first: " + sr.call.Fallback + ")"
	}
	writeError(w, sr.call.From, sr.call.Status, msg)
}

func (sr *sideRoute) record(c *candidate, cost *float64) {
	p, model, operation := &c.p, c.model, sr.operation
	call := sr.call
	call.Provider = p.ID
	to := usageTarget{provider: p.ID, model: model}
	if sr.tries == 0 {
		call.To, call.refused = "", true
	} else {
		call.To = call.From
		to = billedOn(p, model)
		to.offset = sr.dispatch
	}
	swapped, routed := usage.ModelOutcome(p.ID, model, sr.wire, call.Usage.Served)
	sr.s.trace.update(sr.tr, func(t *Route) {
		t.Provider, t.Model, t.Served, t.Archive = p.ID, call.Model, call.Usage.Served, call.archiveName()
		t.Done, t.Status, t.Millis, t.Error = true, call.Status, call.Millis, call.Error
		t.Tokens, t.Output = call.Usage.Input+call.Usage.Output, call.Usage.Output
		if sr.tries > 0 {
			try := &t.Tries[sr.tries-1]
			try.Served, try.Swapped, try.Routed = call.Usage.Served, swapped, routed
			t.Swapped, t.Routed = swapped, routed
			t.Usage = routeUsage(to, try, call.Usage)
		}
	})
	rec := call.usageRecord(to, sr.tries)
	rec.Wire = sr.wire
	if sr.r == nil {
		rec.Rejected = sr.tries == 0
		usage.Append(rec)
	} else if sr.tries == 0 {
		logTurnedAway(sr.r, call, model, operation)
	} else {
		rec.Operation, rec.OwnCost = operation, cost
		appendUsage(sr.r, rec)
	}
	sr.s.record(*call)
}

func mediaError(p *provider.Provider, err error) error {
	if err == nil {
		return nil
	}
	raw := err.Error()
	if safe := p.MaskError(raw); safe != raw {
		return errors.New(safe)
	}
	return err
}

func candidateOf(p provider.Provider, model string) candidate {
	c := candidate{p: p, model: model, rest: p.ID}
	switch {
	case p.Account != nil:
		if own, err := provider.Find(p.ID); err == nil && own.Account != nil && !strings.EqualFold(own.Account.User, p.Account.User) {
			c.rest = p.ID + "@" + p.Account.User
		}
	case p.Key != "" && len(p.KeysOn()) > 1:
		c.rest = p.ID + "#" + provider.KeyID(p.Key)
	}
	return c
}
