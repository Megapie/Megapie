package gateway

import (
	"net/http"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// The destination that served this attempt, after routing and key selection.
// Retain only the key identifier, never the key itself.
type usageTarget struct {
	provider, host, model, endpoint string
	keyID, keyName, account         string
	offset                          time.Duration // dispatch relative to the row start
}

func billedOn(p *provider.Provider, model string) usageTarget {
	to := usageTarget{provider: p.ID, host: p.Where(), model: model}
	if p.Account != nil {
		to.account = p.Account.User
	} else if p.Key != "" {
		to.keyID, to.keyName = provider.KeyID(p.Key), p.KeyName
	}
	return to
}

func (c *Call) usageRecord(to usageTarget, tries int) usage.Record {
	u := c.Usage.billed()
	rec := usage.Record{
		RouteID: c.Route, Time: c.Time, PriceOffset: to.offset, Agent: c.Agent, Via: c.Via, Kind: c.Kind,
		Provider: to.provider, Host: to.host, Model: to.model, Endpoint: to.endpoint,
		ProviderKeyID: to.keyID, ProviderKeyName: to.keyName, ProviderAccount: to.account,
		Requested: c.Model, Served: u.Served, Upstream: u.Upstream, TierServed: u.Tier,
		Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite,
		CacheWrite1h: u.CacheWrite1h, CacheUnknown: u.cacheNotCounted(), Reasoning: u.Reasoning, Credits: u.Credits,
		Millis: c.Millis, Status: c.Status, TTFT: c.TTFT, FirstText: c.FirstText,
		FirstReasoning: c.FirstReasoning, ReasoningHidden: c.ReasoningHidden, Flow: c.Flow,
		RequestID: u.RequestID, ResponseID: u.ResponseID, Stop: u.Stop, Archive: c.archiveName(),
	}
	if tries > 1 {
		rec.Tries = tries
	}
	failedWith(&rec, c.Status, c.Error, u.ErrType)
	return rec
}

// A generation keeps its latest attempt until the next account accepts
// the request. An account skipped by the route never starts a new charge.
type generationUsage struct {
	target                     usageTarget
	attempt                    *Try
	reply                      *holdWriter
	tierAsked                  string
	sent, own, retried, queued int64

	proto  provider.Protocol // the agent's
	live   *liveRow
	before int64 // live's content as the try began
	took   bool  // estimateUnsaid's
	prompt func() *Prompt
}

func (g *generationUsage) timing(call *Call, first, asked, wrote time.Time) {
	if wrote.IsZero() || call.TTFT <= 0 {
		return
	}
	t := g.attempt
	sent := max(wrote.Sub(call.Time).Milliseconds(), 1)
	if t.Net != nil {
		// A large body may still be going up after the write (cheez_ai on X).
		sent += int64(t.Net.late)
	}
	g.sent = min(sent, call.TTFT)
	g.own, g.retried, g.queued = splitSent(g.sent, call.Time, first, t.Start, asked, t.Queued, t.Net)
}

// A handed-on row starts with its try. The final row and route start at ingress.
func (g *generationUsage) from(start time.Time) usageTarget {
	to := g.target
	to.offset += g.attempt.Start.Sub(start)
	return to
}

func (g *generationUsage) row(call *Call, tries int, start time.Time) usage.Record {
	rec := call.usageRecord(g.from(start), tries)
	rec.Time = start
	rec.Wire, rec.Effort, rec.TierSent = g.attempt.Wire, g.attempt.Effort, g.attempt.Tier
	rec.TierAsked = g.tierAsked
	return rec
}

func (g *generationUsage) charges(call *Call) []RouteUsage {
	return routeUsage(g.from(call.Time), g.attempt, call.Usage)
}

// wrote is the content the try's vendor wrote: what the agent got of it, and
// what is held of it still.
func (g *generationUsage) wrote() int64 {
	n := g.live.content() - g.before
	if !g.reply.passing {
		held := liveContentCounter{proto: g.proto}
		held.add(g.reply.held.Bytes())
		n += held.content()
	}
	return n
}

// estimateUnsaid puts on rec what the call used that its vendor didn't say,
// for the caps that count it (usage.Record.WithEstimates): the prompt as the
// gateway reads it from the body, and the tokens the reply's content comes
// to. The vendor says all of it with a reply's end, so one that ended with
// its usage has nothing to estimate, and one cut off before that has used at
// least what had come of it. took says the vendor took the request: it
// answered it, or was still at it when the agent or magpie ended it. One it
// failed before a word of a reply used nothing.
func estimateUnsaid(rec *usage.Record, took bool, wrote func() int64, prompt func() *Prompt) {
	said, ended := rec.Input+rec.CacheRead+rec.CacheWrite, rec.Status < 400 && rec.Error == ""
	if said > 0 && rec.Output > 0 && ended {
		return
	}
	out := liveRates.tokens(rec.Provider, unprefixed(rec.Model), wrote())
	if !took && out == 0 {
		return
	}
	if said == 0 {
		if p := prompt(); p != nil {
			rec.EstInput, rec.EstCacheRead = p.Tokens-p.again, p.again
		}
	}
	if rec.Output == 0 || !ended {
		rec.EstOutput = max(out-rec.Output, 0)
	}
}

func (g *generationUsage) handoff(r *http.Request, call *Call, log *trace, tr *Route) {
	t := g.attempt
	rec := g.row(call, 0, t.Start)
	rec.HandedOn = true
	estimateUnsaid(&rec, g.took, g.wrote, g.prompt)
	rec.Millis = t.Millis
	rec.TTFT, rec.FirstText, rec.FirstReasoning = t.TTFT, t.FirstText, t.FirstReasoning
	rec.ReasoningHidden, rec.Flow = t.ReasoningHidden, t.Flow
	rec.ResponseID, rec.Stop = "", ""
	if usage.ObservedBodies() != usage.NoBodies {
		rec.BodyIn = call.requestForExport()
		rec.BodyOut = bodyForExport(string(g.reply.held.Bytes()), false)
	}
	if charges := g.charges(call); len(charges) > 0 {
		log.update(tr, func(t *Route) { t.Usage = append(t.Usage, charges...) })
	}
	appendAdvised(r, rec, call.Usage)
}

func (g *generationUsage) finish(r *http.Request, call *Call, tries int, prompt *Prompt) {
	rec := g.row(call, tries, call.Time)
	rec.Sent, rec.Own, rec.Retried, rec.Queued = g.sent, g.own, g.retried, g.queued
	estimateUnsaid(&rec, g.took, g.wrote, g.prompt)
	recordTraffic(r, &rec, prompt)
	withBodies(&rec, call)
	appendAdvised(r, rec, call.Usage)
	if call.Status < 400 {
		to := g.target
		logNativeSearches(r.Context(), call.Usage.searches, call.Time, call.Agent, to.provider, to.host, to.model)
	}
}

// splitSent tells what of sent, the ms from the request (start) to its
// answering try's body written, was magpie's own work, the tries that
// failed first with their pauses (from the first try's start to this
// one's), and this try's wait for a slot (queued). asked is when the
// request that went out began to (GetConn, zero when unknown):
// after it is connecting and sending the body, which is neither. #1532:
// OpenCode Go held a try ~100 s before its 503, and the detail called the
// whole of it magpie's.
func splitSent(sent int64, start, firstBegan, began, asked time.Time, queued int64, timing *TryNet) (own, retried, waited int64) {
	retried = min(max(began.Sub(firstBegan).Milliseconds(), 0), sent)
	waited = min(max(queued, 0), sent-retried)
	own = sent - retried - waited
	if !asked.IsZero() {
		// before the first try, and in this one up to its going out
		before := firstBegan.Sub(start) + asked.Sub(began)
		own = min(max(before.Milliseconds()-waited, 0), own)
		// asked is the last GetConn. Time from the first to the last
		// includes the vendor's wait before a resend in this same try.
		if timing != nil && timing.Before > 0 {
			earlier := min(int64(timing.Before), own)
			own -= earlier
			retried += earlier
		}
	}
	if own < 1 {
		// under a ms, still known: a record with none has no split
		own = 1
	}
	return own, retried, waited
}
