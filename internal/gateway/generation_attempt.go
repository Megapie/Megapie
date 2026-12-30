package gateway

import (
	"context"
	"net/http"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A generationAttempt sends to the member already chosen by the walk. It
// has no access to the remaining candidates or the retry policy.
type generationAttempt struct {
	req    *http.Request
	from   provider.Protocol
	member *candidate
	reply  *holdWriter
	call   *Call
	route  *Route
	try    *Try

	dispatch time.Time
	wire     wireAt
	net      netTrace
	picks    func() []provider.AutoPick
	entry    func() (string, string)
}

func (a *generationAttempt) begin(log *trace, asker *backAsker) {
	c, t, hw := a.member, a.try, a.reply
	hw.first.start = t.Start
	first := log.firstContent(a.route)
	hw.first.onFirst = func(ms int64) {
		asker.answered()
		first(ms)
	}
	window := windowOf(c.p, c.model)
	log.update(a.route, func(r *Route) {
		r.startTry(c, t)
		r.imageProvider = r.Provider
		r.window = window
		if r.Prompt != nil && !r.Done {
			r.Prompt = livePrompt(r.Prompt, window)
		}
	})
}

// A translated stream cut off at its token limit can ask again on the
// same account. Only the first try waited for the slot.
func (a *generationAttempt) again(log *trace, msg string) {
	now := time.Now()
	written := a.net.again()
	t := a.try
	timing := written.timing(t.Start, t.Queued)
	message := a.member.p.MaskError(msg)
	log.update(a.route, func(r *Route) {
		was := &r.Tries[len(r.Tries)-1]
		was.Done, was.Status, was.Error, was.Fail = true, http.StatusBadGateway, message, failRoom
		was.Millis, was.Net = now.Sub(t.Start).Milliseconds(), timing
		t.Start, t.Queued = now, 0
		a.dispatch = now
		r.Tries = append(r.Tries, *t)
	})
	a.reply.startOver(now)
}

func (a *generationAttempt) send(s *Server, ctx context.Context, seat attemptSeat, body []byte, more *voidAsk) {
	defer seat.release.finish()
	c, hw, r := a.member, a.reply, a.req
	ctx, stop := context.WithCancel(withWireAt(ctx, &a.wire))
	defer stop()
	hw.stop, hw.name = stop, c.p.Name
	ctx = withVoidAsk(ctx, more)
	if more != nil {
		more.again = func(msg string) { a.again(&s.trace, msg) }
	}
	if magpieAsks(r) {
		hw.tierStamp = func(h http.Header) { stampTier(h, c.p, a.wire.tier) }
	}
	if sentBy(c.p) == "claude" {
		ctx, a.entry = withEntry(ctx)
	}
	if autoPicks(c) {
		ctx, a.picks = provider.WithAutoPicks(ctx, func(m string) { noteMember(hw, r, c.p, m) })
	}
	ctx = a.net.track(ctx)
	hw.sending = a.net.sending
	ctx = withReplySink(ctx, c.p.ID, hw.heardUpstream)
	if c.p.IsRemoteMagpie() {
		ctx = withThereSink(ctx, c.p.ID, hw.setThere)
	}
	ctx = seat.minute.attach(ctx)
	claim := s.lanes.began(c.who())
	if c.p.Account != nil && (c.p.Account.Agent == "codex" || c.p.Account.Agent == "claude") {
		ctx = withReadClaim(ctx, claim)
	} else {
		claim.told()
	}
	defer hw.watch()()
	defer notePhase(ctx, phaseUpstream)()
	a.dispatch = time.Now()
	a.call.Status, a.call.Error = s.attempt(hw, r.WithContext(ctx), a.from, c.p, c.model, body, a.call)
}

func (a *generationAttempt) finish(first time.Time, tierAsked string) (time.Time, generationUsage) {
	c, t, hw, call := a.member, a.try, a.reply, a.call
	ended := time.Now()
	written := a.net.written()
	if a.wire.set {
		t.Effort = a.wire.effort
	}
	t.Tier = a.wire.tier
	if c.p.IsRemoteMagpie() {
		if tier, ok := hw.sentThere(); ok {
			t.Tier = tier
		}
		t.Remote = hw.remoteOf(c.p)
	}
	t.Done, t.Status, t.Error = true, call.Status, call.Error
	t.Millis = ended.Sub(t.Start).Milliseconds()
	t.Pin, t.TierServed = c.p.ClinePassAsked(c.model), call.Usage.Tier
	t.Net, t.SentBy = written.timing(t.Start, t.Queued), sentBy(c.p)
	if a.wire.model != c.model {
		t.Wire = a.wire.model
	}
	if a.picks != nil {
		t.Auto = a.picks()
	}
	if a.entry != nil {
		t.Entry, t.EntryWhy = a.entry()
	}
	t.Swapped, t.Routed = call.Usage.resolveModel(a.req.Context(), c.p.ID, c.model, t.Wire)
	t.Served, t.Upstream, t.Counted = call.Usage.Served, call.Usage.Upstream, call.Usage.Counted
	t.TTFT, t.FirstText = hw.first.ms()
	sentAt := written.sentAt(t.Start)
	reasoning := call.Usage.billed().Reasoning
	t.FirstReasoning = hw.first.reasonedFrom(t.Start, sentAt, reasoning)
	t.ReasoningHidden = hw.first.hidesReasoning(call.To, reasoning)
	t.Flow = hw.first.flowFor(call.Usage.Reasoning)
	call.ReasoningHidden, call.Flow = t.ReasoningHidden, t.Flow
	before := t.Start.Sub(call.Time)
	call.TTFT, call.FirstText = sinceStart(before, hw.first.first), sinceStart(before, hw.first.text)
	call.FirstReasoning = hw.first.reasonedFrom(call.Time, sentAt, reasoning)
	to := billedOn(&c.p, c.model)
	if !a.dispatch.IsZero() {
		to.offset = written.sentAt(a.dispatch).Sub(t.Start)
	}
	to.endpoint = endpointOf(a.req, a.from, call.To, c.p, c.model)
	bill := generationUsage{target: to, attempt: t, reply: hw, tierAsked: tierAsked}
	bill.timing(call, first, written.last.getConn, written.last.wrote)
	return ended, bill
}
