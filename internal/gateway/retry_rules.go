package gateway

import (
	"math/rand/v2"
	"net/http"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// retryRules are the user's say in how a failed request is asked again
// (#10287, HeavenZhi on X): Settings' RetryCount, RetryCodes and
// PassCodes, each a provider's own over it when set. They change when
// and how often the existing asks happen (retryInPlace, classify),
// never how: the pauses, a Retry-After, a rest and what is never asked
// again stay magpie's.
type retryRules struct {
	// count is how many more times the last one left is asked again in
	// place, -1 for magpie's own (lastRetries, rateRetries)
	count int
	// An empty list leaves the decision to retryable and passing.
	retry []settings.CodeSpan
	// pass are the statuses handed to the agent at once
	pass []settings.CodeSpan
}

func rulesOf(p provider.Provider) retryRules {
	r := retryRules{count: -1}
	if n := p.RetryCount; n != nil {
		r.count = min(max(*n, 0), settings.RetryCountMost)
	}
	r.retry = settings.Codes(p.RetryCodes)
	r.pass = settings.Codes(p.PassCodes)
	return r
}

// passes says a failure at code goes to the agent as it came: nothing
// asks it again, of this one or another.
func (r retryRules) passes(code int) bool {
	return code >= 400 && settings.CodesHave(r.pass, code)
}

// leftOut says a failure at code isn't asked again in place: a list of
// codes to retry is set without it, or it passes. Another account or
// member is still asked, as magpie would, for its own reasons.
func (r retryRules) leftOut(code int) bool {
	return r.passes(code) || len(r.retry) != 0 && code >= 400 && !settings.CodesHave(r.retry, code)
}

// listed says the user asked for code to be asked again.
func (r retryRules) listed(code int) bool {
	return len(r.retry) != 0 && !r.passes(code) && settings.CodesHave(r.retry, code)
}

// most is how many times the last one left is asked again, magpie's own
// being own.
func (r retryRules) most(own int) int {
	if r.count >= 0 {
		return r.count
	}
	return own
}

// asksAgain says whether the again'th ask again in place (from 0) of a
// failure magpie asks again as own says is
// within the rules: magpie's kind of failure and a count of the user's.
// own is passing or passingOwn. Whatever the count, a pause is
// no shorter than magpie's own for that ask, a Retry-After, or
// longestPause after magpie's own run out, and a wait longer than
// longestPause isn't waited for here (a rest and a patience are).
func (r retryRules) asksAgain(status int, header http.Header, e errorText, again int, own func(int) (time.Duration, bool)) (time.Duration, bool) {
	if r.leftOut(status) {
		return 0, false
	}
	if r.count < 0 && !r.listed(status) {
		return own(again)
	}
	if r.count >= 0 && again >= r.count {
		return 0, false
	}
	if wait, ok := own(again); ok {
		return wait, true
	}
	if r.count < 0 && again >= lastRetries {
		// a code only the user listed, asked as often as a busy one
		return 0, false
	}
	// past magpie's own asks, or a code only the user listed: a kind
	// magpie asks again at all (its first ask), or one the user listed
	// that is no refusal of the request's content or the account
	if _, ok := own(0); !ok && !(r.listed(status) && e.userMayRetry(status)) {
		return 0, false
	}
	if e.emptyAnswer() {
		// a model that answered nothing was asked again already
		// (emptyRetries): once, as magpie does
		return 0, false
	}
	if askedInFull(header) {
		return 0, false
	}
	wait := min(retryPause<<min(again, 16), longestPause)
	if d := retryAfter(header, time.Now()); d > 0 {
		wait = max(wait, d)
	}
	if wait > longestPause {
		return 0, false
	}
	return wait, true
}

func (e errorText) emptyAnswer() bool {
	return bodyHas(e.body, emptyReply)
}

// userMayRetry says a failure magpie doesn't ask again may be at the
// user's word (RetryCodes): not a refusal of what the request says (a
// content or safety filter, a policy, a region's law), nor of the
// account (its sign-in, its money, its plan, a restriction), nor a
// request too long for the model, none of which a second ask changes,
// and some of which an account is flagged for asking again.
func (e errorText) userMayRetry(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusUnavailableForLegalReasons, http.StatusRequestEntityTooLarge:
		return false
	}
	body := e.body
	if _, refused := policyRefusal(body); refused {
		return false
	}
	words := e.words
	if promptRefused(status, body) || keyRefused(status, e.sample) || protectionRefused(status, body) || zdrRefused(status, body) || retentionRefused(status, words) || legalRefused(status, words) ||
		provider.RestrictionSaid(status, body) || tooLong(status, string(words)) ||
		moneySaid(words) || e.walled() || bodyHas(body, didNotStream) || bodyHas(body, cutVoidWords) {
		return false
	}
	switch e.failure(status) {
	case failQuota, failCredit, failRestricted:
		return false
	}
	return true
}

type upstreamFailure struct {
	errorText
	retryable, listedOnly       bool
	sessionRequired, incomplete bool
}

func (e errorText) requestFailure(status int) upstreamFailure {
	f := upstreamFailure{errorText: e, sessionRequired: sessionIDRequired(status, e.body), incomplete: bodyArrivalTimeout(status, e.body)}
	f.retryable = f.incomplete || f.sessionRequired || e.retryableRequest(status)
	return f
}

func (rules retryRules) failure(p provider.Provider, status int, text errorText) upstreamFailure {
	f := text.requestFailure(status)
	f.listedOnly = !f.retryable && rules.listed(status) && text.userMayRetry(status)
	f.retryable = f.retryable || f.listedOnly || p.AccountOverdue(status, text.words) || p.ModelUnavailable(status, text.body)
	return f
}

// The chat route also considers the stream and the other accounts still available.
type routeResult struct {
	upstreamFailure
	status                    int
	header                    http.Header
	rules                     retryRules
	busy, unserved            bool
	connectionReset           bool
	throttle                  provider.Throttle
	held, sharedPool          bool
	refused                   bool
	overloaded, overloadSpent bool
	clientRetries, protected  bool
}

func (rules retryRules) classify(h *holdWriter, c *candidate) routeResult {
	out := routeResult{status: h.code(), header: h.header, rules: rules, sharedPool: h.sharedPool, refused: h.refused}
	if h.passing || h.given || rules.passes(out.status) {
		return out
	}
	out.errorText = h.errText()
	if h.refused {
		out.retryable = true
	} else if out.status >= 400 {
		out.upstreamFailure = rules.failure(h.p, out.status, out.errorText)
		out.retryable = out.retryable || h.modelState || h.sessionRequired
	}
	out.sessionRequired = out.sessionRequired || h.sessionRequired
	out.incomplete = out.incomplete || h.wantWhole && strings.HasPrefix(h.failMsg, incompleteReply)
	if out.retryable {
		// Bind the cause to this attempt's copy. A 429 understood by the
		// provider must mean the same to the queue, retries and the log.
		code := out.carriedStatus(out.status)
		out.reason, out.throttle = out.causeFor(c, code)
		out.code = code
		out.unserved = out.reason == failOther && out.missingModel(c, out.status)
		out.connectionReset = codexReset(out.status, out.body)
		switch out.throttle {
		case provider.ConcurrencyQueue, provider.ModelQueue:
			out.busy = true
		case provider.NoThrottle:
			out.busy = !out.unserved && out.errorText.busy(out.status)
		}
	}
	return out
}

func (r *routeResult) retryInPlace(c *candidate, again int) (time.Duration, bool) {
	if !r.retryable || r.unserved || c.retryInPlaceOff() {
		return 0, false
	}
	return r.rules.asksAgain(r.status, r.header, r.errorText, again, r.passingOwn)
}

// jittered is a pause of about d, between half and one and a half of it,
// so the many requests one burst of concurrency turned away aren't all
// sent again in the same instant, to be turned away again together.
func jittered(d time.Duration) time.Duration {
	if d <= 1 {
		return d
	}
	return d/2 + rand.N(d)
}

// passingOwn is the provider's pause before applying user retry rules.
func (r *routeResult) passingOwn(again int) (time.Duration, bool) {
	if r.throttle == provider.ModelQueue || r.throttle == provider.TokenRate {
		// A shared queue waits for the next round. A token window rests.
		return 0, false
	}
	if r.throttle != provider.ConcurrencyQueue || routedThere(r.header) {
		return r.passing(r.status, r.header, again)
	}
	wait := jittered(retryPause << again)
	if d := retryAfter(r.header, time.Now()); d > 0 {
		wait = d
	}
	return wait, wait <= longestPause && again < rateRetries
}

func (r *routeResult) outOfQuota() bool {
	return r.reason == failQuota || r.reason == failCredit
}
