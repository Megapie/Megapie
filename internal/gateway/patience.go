package gateway

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
)

// didNotStream is in the error for an upstream that answered a stream
// request with a whole reply: no ask of it will read as a stream, however
// often it goes out, so it is no failure a moment may mend — the same-one
// retries (passing) and a group's patience (busy) both leave it alone.
const didNotStream = "did not stream"

// A group's patience (#1418): when every member has failed in a way that
// passes — overloaded, busy, rate limited for a moment — and nothing of a
// reply has gone to the agent, the request isn't ended on the last one's
// error. After a pause, longer each round and never shorter than a
// member's Retry-After, those members are asked again in turn, for as long
// as singlePatience lasts, counted from the
// first time every member had failed, when the agent would have had the
// error. The members take turns: the last one isn't first asked again
// alone, as the last one left of a plain provider is (passing), while
// another member is busy too. A streaming agent is kept alive with SSE
// comments through the pause, as through a held stream. A plain provider,
// which the agent picked as itself, is kept the same way once the retries
// passing gives the last one left are spent, its accounts its members.

// singlePatience is how long a request is kept once every candidate has
// failed in a way that passes and the same-one retries (passing) are
// spent (zoecats on Discord).
var singlePatience = 60 * time.Second

// replanRounds is how many times the members are asked again, at most:
// a backstop that never comes before the patience does (#1418).
const replanRounds = 12

// replanLongest is the longest pause between rounds: 30 times retryPause,
// 30s.
func replanLongest() time.Duration { return 30 * retryPause }

// busyTry is a member that failed in a way that passes, and when it may
// be asked again: now, or when its Retry-After says.
type busyTry struct {
	c     candidate
	ready time.Time
}

// busy says whether a failure is one a member may be over in a moment:
// overloaded, unavailable, timed out, too busy (demandRefused), or a
// rate limit that isn't the plan's or the money's, nor an account's
// token wall (walled). A proxy
// that refused the connection, a quota used up, response protection's
// 502, a void cut at its length (cutVoidWords, #2972), an upstream
// that answered a stream request with a whole reply (didNotStream), or
// the Qoder plugin's queue answer (queued) isn't: each fails the same
// however often it is asked.
func (e errorText) busy(status int) bool {
	body := e.body
	switch {
	case busyStatus(status):
		_, refused := policyRefusal(body)
		return e.failure(status) == failOther && !protectionRefused(status, body) && !refused &&
			!historyRefused(status, e.words) &&
			!bodyHas(body, didNotStream) &&
			!bodyHas(body, cutVoidWords) &&
			!queued(e.words)
	case status == 429 || concurrentLimit(status, e.words):
		return e.failure(status) == failRate && !moneySaid(e.words) && !e.walled()
	case demandRefused(status, e.words):
		// the vendor too busy for anyone just now under another status,
		// AutoClaw's 403 "We're experiencing high demand right now.
		// Please try again shortly" (煮酒 on Discord, 12-07)
		return e.failure(status) == failOther && !queued(e.words)
	}
	return false
}

// moneySaid says a rate limit's 429 speaks of the account's money
// (creditWords), which a moment doesn't mend. A limit per minute its own
// words name (minuteRate: TPM, RPM, a minute's window, and no balance
// spent) is a rate limit whatever billing advice follows: OpenAI's TPM
// 429 ends "You can increase your rate limit by adding a payment method
// to your account at https://platform.openai.com/account/billing.", and
// read as money it was neither asked again nor waited for (#7274). So is
// the vendor too busy for anyone (demanded) whatever it says of buying
// priority (煮酒 on Discord, 12-07).
func moneySaid(words []byte) bool {
	return creditWords.Match(words) && !minuteRate(words) && !demanded(words)
}

// queuedWords matches the 503 the Qoder plugin answers when Qoder put a
// request in the model's queue (its code 10605) and magpie has another
// candidate to ask (#4049: "Qoder queued the request for efficient (this
// plan's queue: p3, 3 ahead); try again in 30s", or "Qoder is busy for
// efficient (this plan's queue: p3); …" when the model's service is out).
// Asked again as a group's patience asks, the members only meet the same
// queue again, every body sent again on every account, a whole round at
// a time (#5346: 217 accounts, one request tried 656 times, 20 GB of
// re-uploaded bodies a day). The last one left is asked untold, and the
// plugin waits the queue out as Qoder's own client does, asking its
// queue status rather than sending the request again. Only the plugin's
// own words are matched: a relay's 503 that names its own queue ("queue
// full", 排队中) is a moment's overload, waited out as before.
var queuedWords = lazyre.New(`(?i)\bqueued the request\b|\bthis plan's queue:`)

// queued says whether a failure's body is the Qoder plugin's queue answer.
func queued(words []byte) bool {
	return queuedWords.Match(words)
}

// busyStatus says whether an error status is one a vendor or the relay in
// front of it gives for a moment's trouble: a timeout, an internal error,
// a gateway or the service unavailable, Anthropic's 529 overloaded, and
// Cloudflare's 520 to 524 (the origin gave an unknown error, is down,
// timed out, unreachable, or slow to answer), which a relay behind
// Cloudflare answers with now and then (vdaoren on Discord: an API-key
// provider's 4xx/5xx went straight to the agent). The same-one retries
// (passing) and the patience's rounds (busy) both read it.
func busyStatus(status int) bool {
	switch status {
	case 408, 500, 502, 503, 504, 529, 520, 521, 522, 523, 524:
		return true
	}
	return false
}

// noteBusy adds c to the members to ask again, once, with when its vendor
// said it may be asked, or its rest for an overload ends. One whose
// provider or reply rules out another try isn't, nor
// one whose status the user's retry rules leave out (#10287).
func noteBusy(list []busyTry, c *candidate, result *routeResult) []busyTry {
	if c.retryInPlaceOff() || result.rules.leftOut(result.status) {
		// never asked again: its failure is the agent's (#1421)
		return list
	}
	if slices.ContainsFunc(list, func(b busyTry) bool { return b.c.restKey() == c.restKey() && b.c.effort == c.effort }) {
		return list
	}
	now := time.Now()
	ready := now.Add(retryAfter(result.header, now))
	if r, ok := c.resting(); ok && overloadRested(r) && r.Until.After(ready) {
		// its vendor said it is overloaded: asked again once that rest is
		// over, longer each time (restOverload), not at the round's pause
		// (希莉綾 on Discord: a ChatGPT account answering 529 was asked
		// again at every round of every request)
		ready = r.Until
	}
	return append(list, busyTry{c: *c, ready: ready})
}

// replan is, of the members that failed so in this round, those to ask
// again and the pause before: retryPause doubled each round up to
// replanLongest, and as long as the soonest Retry-After. budget is
// counted from waitFrom. ok is false when the rounds are spent, or the
// budget doesn't cover the pause.
func replan(list []busyTry, round int, waitFrom time.Time, budget time.Duration) ([]candidate, time.Duration, bool) {
	if len(list) == 0 || round >= replanRounds || budget <= 0 {
		return nil, 0, false
	}
	now := time.Now()
	wait := min(retryPause<<(round+1), replanLongest())
	// a vendor's time is read in whole seconds: one back within a second
	// past the budget is asked as the budget ends, not given up on
	// (zoecats on Discord: "will reset in 1 minutes" against the minute a
	// lone provider waits by default, which the moment between the
	// failure and its note put a hair past)
	list = slices.Clone(list)
	end := waitFrom.Add(budget)
	for i, b := range list {
		if b.ready.After(end) && !b.ready.After(end.Add(time.Second)) {
			list[i].ready = end
		}
	}
	soonest := list[0].ready
	for _, b := range list[1:] {
		soonest = minTime(soonest, b.ready)
	}
	wait = max(wait, soonest.Sub(now))
	at := now.Add(wait)
	if at.After(end) {
		return nil, 0, false // the budget is spent
	}
	var next, later []candidate
	for _, b := range list {
		if b.ready.After(at) {
			if restsOverloaded(b) {
				continue // carried to the round after (carriedOver)
			}
			later = append(later, b.c) // still asking for time: after those back
			continue
		}
		next = append(next, b.c)
	}
	if len(next) == 0 {
		// none is back by the pause: those asking for time are asked
		// after it as before, an overloaded one held as the last left
		for _, b := range list {
			if b.ready.After(at) && restsOverloaded(b) {
				later = append(later, b.c)
			}
		}
	}
	return append(next, later...), wait, true
}

// restsOverloaded: b's vendor said it is overloaded, and it rests so
// (restOverload). Asked before that rest is over, it would be held, the
// agent answered the 529 as the last one left (holdsFor).
func restsOverloaded(b busyTry) bool {
	r, ok := b.c.resting()
	return ok && overloadRested(r)
}

// carriedOver is what of list a round of replan leaves for the round
// after: a member resting for an overload past the round's pause, asked
// once that rest is over, while its patience lasts. Asked in the round
// after one back sooner, it was held as the last one left and the agent
// was answered 529, a member back well inside the patience never asked
// (#9367).
func carriedOver(list []busyTry, next []candidate) []busyTry {
	var keep []busyTry
	for i := range list {
		b := &list[i]
		asked := someOf(next, func(c *candidate) bool { return c.restKey() == b.c.restKey() && c.effort == b.c.effort })
		if !asked && restsOverloaded(*b) {
			keep = append(keep, list[i:i+1]...)
		}
	}
	return keep
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// pauseAlive waits d, keeping a streaming agent alive as a held stream
// does once the request has gone keepHeldAfter without a word. false: the
// agent went away first. A pause ends early once moved (when given) says
// a provider about to be asked again was saved at another address
// (readdressedOf).
func pauseAlive(ctx context.Context, w http.ResponseWriter, kept *keptAlive, streams bool, start time.Time, d time.Duration, moved func() bool) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	edits := editsOf(moved)
	if moved != nil && moved() {
		return true // saved elsewhere while it was asked
	}
	var hw *holdWriter
	if streams && kept != nil && kept.proto != provider.Gemini {
		hw = newHoldWriter(w, true)
		hw.alive, hw.streams = kept, true
	}
	tick := time.NewTicker(min(watchEvery, max(d, time.Millisecond)))
	defer tick.Stop()
	for {
		if hw != nil && time.Since(start) >= hw.heldAfter() {
			hw.keepAlive()
		}
		select {
		case <-t.C:
			return true
		case <-ctx.Done():
			return false
		case <-tick.C:
		case <-edits:
			if moved() {
				return true
			}
			edits = provider.Edited()
		}
	}
}

// pauseUntilReaddressed waits d, or until moved (when given) says a
// provider about to be asked again was saved at another address. false:
// ctx ended first.
func pauseUntilReaddressed(ctx context.Context, d time.Duration, moved func() bool) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	edits := editsOf(moved)
	if moved != nil && moved() {
		return true // saved elsewhere while it was asked
	}
	for {
		select {
		case <-t.C:
			return true
		case <-ctx.Done():
			return false
		case <-edits:
			if moved() {
				return true
			}
			edits = provider.Edited()
		}
	}
}

// editsOf is provider.Edited when there is a moved to ask, else a channel
// that never fires.
func editsOf(moved func() bool) <-chan struct{} {
	if moved == nil {
		return nil
	}
	return provider.Edited()
}

// readdressedOf says whether any of cs is a Remote magpie saved at another
// address since the request read it: the user typed its new address in
// while the request paused before asking it again (le13ure on X). nil
// when none of cs is a Remote magpie, for a pause that never wakes early.
func readdressedOf(cs []candidate) func() bool {
	if !someOf(cs, func(c *candidate) bool { return c.p.IsRemoteMagpie() }) {
		return nil
	}
	return func() bool {
		return someOf(cs, func(c *candidate) bool {
			_, ok := provider.Readdressed(c.p)
			return ok
		})
	}
}
