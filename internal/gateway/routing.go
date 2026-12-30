package gateway

// Routing spreads a provider's requests over the keys or accounts it has
// on (see provider.Provider.Routing): smartly, in order, in turn, or the
// least used first. Whichever goes first, a key that suits the request
// still goes before one that doesn't, and one resting after a failure
// waits at the back for as long as its failure says: out of credit for
// half an hour, out of quota until it says it resets — or, for a
// subscription, until the window it filled does — rate limited until it
// says to try again, and otherwise a minute, longer each time it fails
// again. A rest's length and what set it go into the trace as they are, so
// what the Routing page says is when the account really comes back.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/egress"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

var routed = struct {
	sync.Mutex
	failures map[string]int     // candidate restKey → failures since it last answered
	slow     map[string]slowRun // candidate restID → its slow starts since it last answered (restSlow)
	// candidate restID → its overloads in a row since it last answered
	// (restOverload)
	overloads map[string]slowRun
	answered  map[string]time.Time // provider ID → when one of its candidates last answered (answeringLately)
}{failures: map[string]int{}, slow: map[string]slowRun{}, overloads: map[string]slowRun{}, answered: map[string]time.Time{}}

// slowRun is a model's slow starts in a row on one account or key, and
// when the last of them was.
type slowRun struct {
	n  int
	at time.Time
}

func served(rest, key string, _ int) {
	routed.Lock()
	delete(routed.failures, rest)
	routed.Unlock()
	clearRest(key)
	xaiServed(rest)
	probeAnswered(key)
}

// servedCandidate records an answer and ends both the provider's rest and,
// when it has one, the candidate's model-specific rest.
func servedCandidate(c *candidate, tokens int) {
	served(c.restKey(), c.restKey(), tokens)
	routed.Lock()
	routed.answered[c.p.ID] = time.Now()
	routed.Unlock()
	provider.NoteServed(c.p, time.Now())
	noteHas(c, time.Now())
	provider.Unretire(c.p.ID, c.model) // back in service, if it was said retired
	if id := c.restID(); id != c.restKey() {
		routed.Lock()
		delete(routed.failures, id)
		delete(routed.slow, id)
		delete(routed.overloads, id)
		routed.Unlock()
		clearRest(id)
	}
}

// forbidden is a plain 403, or a plain 5xx (plainUnavailable), one
// request was given, and the rest it took: what forbiddenAlike and
// unforbid read.
type forbidden struct {
	c     candidate
	rest  Rest
	try   int    // its index in the route's Tries, -1 untraced
	words string // a 5xx's status and words (refusalWords); "" for a 403
}

// plainForbidden says a reply is a 403 that says nothing of why: no
// quota, credit, rate, verification, restriction, a model not served, nor
// the vendor too busy (vendorOverloaded), whose 403 every account meets.
// Such a 403 may be the key's or the request's.
func (e errorText) plainForbidden(c *candidate, status int) bool {
	return status == http.StatusForbidden && e.failureOf(c, status) == failOther &&
		!e.vendorOverloaded(status) && !e.missingModel(c, status)
}

// plainUnavailable says a reply is a 500, 502 or 503 that says nothing
// the account is at fault for, nor that the vendor is busy: no quota,
// credit, rate, overload (vendorOverloaded), no proxy down, not ChatGPT's
// reset (codexReset) or its protection refusal, each read on its own
// path. Such a 5xx may be an outage or the request's: an upstream, or a
// plugin putting its upstream's error in its own words, refusing a
// request it will always refuse (mycf_711 on Discord: 127 of one
// provider's 128 503s, "AIError AI服务异常" word for word, were one
// agent's request with an empty tool schema, and each walked every
// account into backoff). forbiddenAlike tells them apart: the same words
// from two accounts, while the provider answers other requests. A request
// that got no reply at all (unansweredWords) isn't one: its words are Go's
// about the connection, the same from every account whatever went wrong.
func (e errorText) plainUnavailable(c *candidate, status int) bool {
	body := e.body
	switch e.carriedStatus(status) {
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable:
	default:
		return false
	}
	_, refused := policyRefusal(body)
	return e.failureOf(c, status) == failOther && !e.vendorOverloaded(status) &&
		!e.modelRefused(status) && !codexReset(status, body) && !protectionRefused(status, body) && !refused &&
		!bodyHas(body, didNotStream) && !unansweredWords.Match(body) && e.refusalWords(status) != ""
}

// unansweredWords are the error Go's client gives a request that had no reply
// at all, as magpie writes it in a 502 (`<provider>: Post "<url>": EOF`):
// the connection closed or reset before a byte of a reply, or wasn't
// made. Two accounts' read word for word alike, the URL being the
// provider's, but say nothing of the request: two ChatGPT accounts'
// "Codex: Post …/backend-api/codex/responses: EOF" were taken for a 5xx
// the request gets (sameRefusal), and a Cindy subagent's turn was told
// the 502 after 1.7s, its last account not asked again after a moment
// as for any other 502 that passes (Zanghaihuase6m on X). The quote may
// come escaped, in the JSON of the error.
var unansweredWords = lazyre.New(`\b(?:Post|Get|Put|Patch|Delete|Head) \\?"[a-z][a-z0-9+.-]*://[^"\s]*\\?": `)

// idRun is a run in an error's words that differs from one try to the
// next: a request or trace id, a timestamp.
var idRun = lazyre.New(`[0-9a-fA-F][0-9a-fA-F-]{11,}|\d{6,}`)

// refusalWords is a 5xx's status and the words it said, ids left out
// (idRun), for two tries' to be compared; "" when it said nothing, as a
// bare 502 from a proxy down does, which proves nothing alike.
func (e errorText) refusalWords(status int) string {
	w := strings.Join(strings.Fields(string(e.words)), " ")
	if w == "" {
		return ""
	}
	w = idRun.ReplaceAllString(w, "#")
	if len(w) > 512 {
		w = w[:512]
	}
	return strconv.Itoa(e.carriedStatus(status)) + " " + w
}

// answeringLately is how recently a provider must have answered a request
// for the same 5xx from two of its accounts to read as the request's: a
// provider answering others is up. One that answered nothing in it may be
// down, and rests as before, so an outage is backed off once this has
// passed since its last answer.
const answeringLately = 5 * time.Minute

// answeredLately says one of provider id's candidates answered a request
// within answeringLately.
func answeredLately(id string) bool {
	routed.Lock()
	at := routed.answered[id]
	routed.Unlock()
	return !at.IsZero() && time.Since(at) < answeringLately
}

// forbiddenAlike is the plain 403s of c's mates earlier in the request:
// another key or account of its provider, asked the same model at the
// same reasoning. Two of them refusing one request alike, it is the
// request that is refused, not each account (plugins#243,
// zygs1083-dotcom: Factory's 403 for a Claude Code wrapper it refused
// rested every account in turn, and the next requests found them all in
// backoff). A plain 5xx (words, refusalWords) is alike only to one of
// the same status and words; a 403 (words "") only to a 403.
// The rest of seen is returned beside them, for the request to keep.
func forbiddenAlike(seen []forbidden, c *candidate, words string) (alike, others []forbidden) {
	for _, f := range seen {
		if f.c.p.ID == c.p.ID && f.c.model == c.model && f.c.effort == c.effort && f.c.who() != c.who() && f.words == words {
			alike = append(alike, f)
		} else {
			others = append(others, f)
		}
	}
	return alike, others
}

// unforbid takes back the rest a plain 403 took and the failures it
// counted, when a mate's alike 403 said the request was what was refused.
// A rest taken since, which isn't this one, stays.
func unforbid(f *forbidden) {
	if f.rest.By == "off" || f.rest.Key == "" {
		return // it neither rested nor counted
	}
	routed.Lock()
	for _, k := range []string{f.c.restKey(), f.c.restID()} {
		if n := routed.failures[k]; n > 1 {
			routed.failures[k] = n - 1
		} else {
			delete(routed.failures, k)
		}
		if f.c.model == "" {
			break // restID is restKey: counted once
		}
	}
	routed.Unlock()
	restingUntil.Lock()
	if until, ok := restingUntil.m[f.rest.Key]; ok && until.Equal(f.rest.Until) {
		delete(restingUntil.m, f.rest.Key)
		delete(restingUntil.note, f.rest.Key)
	}
	restingUntil.Unlock()
}

// clearRest wakes a candidate that just answered, whether it was tried after
// a provider rest or after a model-specific rest.
func clearRest(key string) {
	restingUntil.Lock()
	kept := keptRest(restingUntil.note[key])
	delete(restingUntil.m, key)
	delete(restingUntil.note, key)
	delete(restingUntil.askedResting, key) // back, it is handed requests again
	restingUntil.Unlock()
	forgetLacks(key, false) // it answered the model (lacking)
	if kept {
		saveRests() // its rung starts over after a restart too
	}
	clearNotice(key) // it answered: its limit is over
}

// How long a candidate sits out, by why it failed.
const (
	creditRest  = 30 * time.Minute // out of credit: until someone tops it up
	quotaRest   = 15 * time.Minute // out of quota, with no word of when it resets
	longestWait = time.Hour        // the most a vendor's own "try again at" is trusted
	// chatgptCreditRest is how long a ChatGPT account out of its credits
	// sits out when neither the refusal nor its reading says when it can
	// answer again: its credits come with the plan, by the month, and its
	// own allowance is back as its five hours renew (PaulT on Discord: a
	// credits-only account was asked every half hour, 402 each time)
	chatgptCreditRest = 5 * time.Hour
	// longestQuota is the most an account out of quota, or failing with a
	// window full, sits out, when it says when it's back: a week's window,
	// and a day over
	longestQuota = 8 * 24 * time.Hour
	longestRetry = 10 * time.Minute // failing again and again
	// longestKeyAuth is the longest backoff after repeated 401 refusals on an
	// API key: the first four failures stay on the short ladder (1m, 2m, 4m,
	// 8m) so a transient relay glitch recovers quickly, then a dead or revoked
	// key climbs up to a day instead of failing every 10 minutes all day
	// (#10949). Editing the key changes its KeyID (fresh immediately), Try now
	// lifts the rest at once.
	longestKeyAuth = 24 * time.Hour
	// overloadRestMost: a vendor too busy for the request
	// (vendorOverloaded) rests the model on that account overloadRest()
	// the first time, twice as long each time it is overloaded again
	// once that rest is over, up to this, each a fifth either way at
	// random so a pool's accounts aren't all back in the same second; a
	// Retry-After longer than that is honoured up to this too
	// (restOverload). Its own ladder, never a step on the account's
	// backoff ladder
	overloadRestMost = 10 * time.Minute
	// overloadForget: an overload this long after the last one is a new
	// spell, overloadRest again
	overloadForget = 30 * time.Minute
	// longestRateRest is the most a rate limit that keeps coming back as
	// soon as its rest is over is waited out, when the vendor says nothing
	// of when (rateRest)
	longestRateRest = 30 * time.Minute
	// rateForget: a rate limit this long after the last one's rest ended
	// is a new one, a minute again
	rateForget = 30 * time.Minute
	// verifyRest: an account Google wants verified (#152) is out until
	// someone does, or lifts its rest in the app
	verifyRest = 30 * time.Minute
	// verifyHold is how long the last one left, refused for verification,
	// is answered that way by magpie without asking again: an agent's
	// reconnects don't all land on the account Google has stopped
	verifyHold = time.Minute
	// restrictedRest: an account its vendor restricted (WorkBuddy's 403
	// 11140, #1849) is out until the vendor lifts it, which takes an
	// appeal, not a wait: hours, not the minutes of a backoff, so a group
	// stops walking every restricted account on every request. Two hours
	// costs one refused request per account every two hours, and a
	// restriction lifted (or a refusal read wrong) is back the same
	// afternoon without anyone acting; the Routing page lifts it at once
	// (Unrest) for a user whose appeal went through
	restrictedRest = 2 * time.Hour
	// disabledRest: an account its vendor disabled for its terms, pending
	// an appeal (Google's "disabled in this account for violation of
	// Terms of Service", Provider.Suspension), is out until the user acts:
	// Check again on its row (Unrest), or removes it. An appeal takes
	// days, and two hours had it asked again, and refused, all day, with
	// nothing left on its row between (canlee886 on X, 12-05: two agy-cli
	// accounts, one banned, and no row said which). A month, kept over a
	// restart (rest_store.go), bounds a misread
	disabledRest = 30 * 24 * time.Hour
	// slowRests is how many slow starts in a row (restSlow) rest a model
	// on an account or key, and slowForget how long after the last one
	// the next starts a new run
	slowRests  = 2
	slowForget = 30 * time.Minute
)

// creditLadder is how long a key its vendor says is out of money sits
// out, by how many times in a row it was refused so (creditBackoff): a
// balance spent, or a spend limit reached, comes back when someone tops
// it up or raises the limit, or when a month's limit turns, not in half
// an hour (PaulT on Discord: an OpenAI key's 402 had it asked, and
// refused, every 30 minutes). The first rest is creditRest still, as a
// relay's 402 can be its own moment's; each refusal after a rest ended
// rests it longer, up to a week. "Try now" lifts it whenever the user
// has topped it up, and an answer clears the count.
var creditLadder = []time.Duration{creditRest, 2 * time.Hour, 8 * time.Hour, 24 * time.Hour, 3 * 24 * time.Hour, 7 * 24 * time.Hour}

// creditSoon: an out-of-credit refusal that says it can pass soon, or
// that a smaller request would: OpenRouter's in-flight budget (a 402
// with Retry-After, "a wait-and-retry case", openrouter.ai/docs/
// api-reference/errors), its "requires more credits, or fewer
// max_tokens … can only afford N" (the request's size, not the balance
// spent), and a vendor's "try again in 30 seconds" or "1 分钟后重试".
// These rest creditRest, as before; they don't climb creditLadder.
var creditSoon = lazyre.New(`(?i)openrouter_in_flight_budget|can only afford|fewer max_tokens|(?:try again|retry)(?: after| in)?\s*\d|\d+\s*(?:秒|分钟|小时)[后後]`)

// creditBackoff is the rest of a key (c, no subscription account) out of
// credit, rested by id: the vendor's own time when it names one (a
// Retry-After, a reset in its body or headers), creditRest when it says
// it can pass soon (creditSoon), else the next rung of creditLadder —
// the same rung while the last rest still runs (the lone key asked all
// the same), one up once it has ended. n is the rung, 0 off the ladder.
func creditBackoff(id string, header http.Header, e errorText, now time.Time) (d time.Duration, by string, n int, guessed bool) {
	if w := e.resetsAt(now); w > 0 {
		return min(w, provider.MaxMonthlyReset), "resets", 0, false
	}
	if w := resetsNoted(header, now); w > 0 {
		return min(w, provider.MaxMonthlyReset), "resets", 0, false
	}
	if retryAfter(header, now) > 0 || creditSoon.Match(e.words) {
		return creditRest, "credit", 0, true
	}
	n = 1
	restingUntil.Lock()
	if prev, ok := restingUntil.note[id]; ok && prev.Why == failCredit && prev.Failures > 0 {
		// its rest gone rather than ended (lifted) starts a new run
		if until, had := restingUntil.m[id]; had && now.Before(until) {
			n = prev.Failures
		} else if had {
			n = prev.Failures + 1
		}
	}
	restingUntil.Unlock()
	return creditLadder[min(n, len(creditLadder))-1], "credit", n, true
}

// pointsSpent: AStudio's 429 for an account whose points are spent,
// "Astron points exhausted": the account's money, as a wallet's balance is
// (creditWords, brokeWords). provider.PointsSpent owns the words.
const pointsSpent = provider.PointsSpent

// allowanceSpent: words saying an allowance is used up, in either order
// ("You've used this period's free allowance", "allowance exhausted"),
// for usedUpWords and plannedWords. "Allowance" alone is no refusal: a
// reply's word for what a plan includes.
const allowanceSpent = `(?:used|exhausted|exceeded|reached|spent|run out of)\b[^.]{0,40}\ballowance|\ballowance\b[^.]{0,24}\b(?:used|exhausted|exceeded|reached|spent|run out|depleted)`

var (
	// creditWords: the account or key has no money left.
	creditWords = lazyre.New(`(?i)insufficient.?(balance|credit|fund)|balance|credit|billing|payment|arrear|overdue|suspended|` + pointsSpent + `|余额|欠费|充值|账户.*(不足|停)`)
	// brokeWords: a 429 that says the balance itself is spent, as Zhipu
	// answers a GLM Coding Plan's key at the pay-as-you-go endpoint (1113
	// "余额不足或无可用资源包，请充值") — out of credit, not a rate limit;
	// WorkBuddy's 429 14018 "Credits exhausted. Please visit the link
	// below to purchase add-on packs…" too (Creat.wu on Discord), and
	// OpenAI's 429 credit_balance_exhausted for an organization whose
	// prepaid API credits are spent: its underscores kept "credits
	// exhausted" from matching, so it read as a rate limit and the same
	// key was asked again rather than the next account. AStudio's model
	// gateway (iFlytek) answers 429 "Astron points exhausted" for an
	// account whose points (通用积分, or 星火积分 for Spark) are spent
	// (pointsSpent)
	brokeWords = lazyre.New(`(?i)insufficient.?(balance|credit|fund)|\bcredits? (are )?exhausted\b|credit.?balance.?exhausted|` + pointsSpent + `|余额不足|欠费|请充值`)
	// quotaWords: it has used up what its plan allows for now. The budget's
	// words needn't sit beside each other: LiteLLM's spent key answers 429
	// "Budget has been exceeded! Key=… (sk-…), Current cost: …, Max budget:
	// …" (#5111, wuxiaoqiang12) — its "has been" broke the pair, and read
	// as a plain rate limit the key was asked again every half an hour
	usedUpWords = lazyre.New(`(?i)quota|usage.?limit|out of budget|budget.{0,32}(exceeded|exhausted)|limit.?reached|(?:hit|reached) your .*limit|limit.{0,24}resets|exceeded.*(plan|limit)|` + allowanceSpent + `|额度|用量|套餐|上限`)
	// rateWords: a 429 that is a short rate limit — requests or tokens per
	// minute — which usedUpWords took for a used-up plan ("Rate limit
	// exceeded", "reached"): as magpie words an upstream error, with
	// "rate_limit_error" for its type, every such 429 was, and rested a
	// quarter of an hour rather than a minute (#153).
	// "Frequency limit" is the English of 频率 (zoecats on Discord).
	rateWords = lazyre.New(`(?i)rate.?limit|\brate exceeded\b|frequency.?limit|too many requests|per.?(second|sec|minute|min)\b|\b[rt]pm\b|频率|太频繁|过于频繁|速率`)
	// concurrentWords: an upstream's refusal for too many requests in flight
	// at once, not a plan's usage window spent. Kimi Code answers 403
	// access_terminated_error "You've reached your concurrent request limit.
	// Please wait for your ongoing requests to finish and try again.", whose
	// "reached your … limit" matched usedUpWords and rested the account for
	// quotaRest (15 minutes) instead of retrying or failing over as a rate
	// limit once an in-flight request finishes.
	concurrentWords = lazyre.New(`(?i)concurrent.?(?:requests?|calls?|connections?).?limit|concurrency.?limit|too many concurrent|并发(?:请求|数)?(?:过多|过高|超限|达到上限|限制)`)
	// concurrentLongWords: explicit quota or longer-window phrases beside a
	// refusal that mean a plan window rather than an in-flight concurrency
	// cap (without "(?:hit|reached) your .*limit", which concurrent request
	// limit messages themselves contain).
	concurrentLongWords = lazyre.New(`(?i)usage.?limit|limit.{0,24}resets|per.?(hour|day|week|month)|\bhours?\b|hourly|daily|weekly|monthly|\b[rt]p[dh]\b|quota|allowance|额度|用量|套餐|限额已用完|小时|每天|每日|每周|每月`)
	// plannedWords: a 429 that says the plan's own allowance is used, rate
	// words or not — a day's free requests, say, or a sub2api key's own
	// 5-hour, day or 7-day limit ("api key 7天限额已用完", sent as
	// rate_limit_exceeded). 使用上限 is "usage limit" in Chinese: Zhipu's
	// 1308 and 1310 say "已达到 5 小时的使用上限", "已达到每周/每月使用上限"
	// under rate_limit_error (#3013).
	// An allowance said used up is one too (allowanceSpent): Token
	// Harbor's free model answers 429 "You've used this period's free
	// allowance. Your next rolling 7-day period starts on 8 Dec 2026 at
	// 12:56 UTC." (Boss_Xiaoyin on X), which named no quota and read as a
	// minute's rate limit, the key asked again every minute for a week.
	plannedWords = lazyre.New(`(?i)quota|usage.?limit|(?:hit|reached) your .*limit|limit.{0,24}resets|per.?(day|week|month)|daily|weekly|monthly|` + allowanceSpent + `|额度|用量|使用上限|套餐|限额已用完`)
	// shortBurstWords: a 429 saying usage or traffic spiked over a short
	// span — SenseTime Raccoon's 200113 "短时间内使用量较高，请稍后再试"
	// (#10845). Its "使用量" carries the substring "用量", which
	// plannedWords and usedUpWords read as a plan's allowance used up,
	// resting the account 15 minutes as out of quota and skipping the
	// same-account 429 backoff retry (passing/busy).
	shortBurstWords = lazyre.New(`短时间(?:内)?(?:使用量|用量|调用量?|请求量?)(?:较高|过高|过多|过大|太大|频繁)`)
	// minuteWords: a 429 that names a window of a minute or less, or the
	// rate itself — tokens or requests per minute, TPM, RPM — which some
	// vendors call a quota all the same: Gemini's "You exceeded your
	// current quota … quotaId GenerateContentPaidTierInputTokensPerModel
	// PerMinute … Please retry in 33s", Vertex's "Quota exceeded for
	// …requests_per_minute_per_project…", Azure's "exceeded token rate
	// limit". Read as a used-up plan, each rested the quarter of an hour
	// of a quota that says nothing of when, with balance left
	// (monater.114514 on Discord). A longer window named beside it
	// (provider.LongLimitWords) is still the plan's.
	minuteWords = lazyre.New(`(?i)per.?(second|minute)|per.?(sec|min)\b|\b[rt]p[ms]\b|(token|call|request) rate limit|每分钟|每秒`)
	// modelCooling is a relay that pools credentials per model saying
	// those of the requested model cooled down: CLIProxyAPI's 429
	// model_cooldown, "All credentials for model model-a are cooling down
	// via provider upstream" (#3039, Welkon's relay), or OmniRoute's "All
	// credentials for the requested model are cooling down"
	modelCooling = lazyre.New(`(?i)credentials for (?:the requested )?model .{0,200}?cooling down`)
	// poolSpent is a relay whose key router has no account left for the
	// model, its allowance first among the reasons: a 503 "auth_unavailable:
	// key-router: no primary or access account of user "XXX" is available
	// for model gpt-6.2-sol (quota exhausted, cooling down or disabled)"
	// (CyberCaius on Discord). Read as an outage, Codex was told to ask
	// again, and did, for an allowance used up. It is the quota refusal its
	// 429 would be (carriedStatus), and the model's alone. A pool with no
	// account that says nothing of a quota stays an outage.
	poolSpent = lazyre.New(`(?i)\bno (?:[^\n(]{0,200} )?accounts?\b[^\n(]{0,200}? available for model [^\s"(]{1,120} \([^)\n]{0,80}?\bquota exhausted`)
	// quotaCodes: a vendor's own code for a used-up allowance, which alone
	// makes a server error (5xx) one over the quota: Claude Code's resets
	// line, the ChatGPT backend's usage_limit_reached, Google's
	// RESOURCE_EXHAUSTED. A 5xx's words don't: a relay's 500 "当前模型 …
	// 负载已经达到上限，请稍后重试" is its load's limit, not the plan's (#1418).
	quotaCodes = lazyre.New(`(?i)limit reached\|\d{10}\b|usage_limit_reached|RESOURCE_EXHAUSTED`)
	// demandWords: a vendor saying it is too busy for anyone just now, in
	// whatever words and under whatever status: AutoClaw's 403 "We're
	// experiencing high demand right now. Please try again shortly, or
	// upgrade to a monthly subscription for priority access." (煮酒 on
	// Discord, 12-07), a model "at capacity", a server "busy" or
	// "overloaded", 服务器繁忙, 负载过高. Its moment passes; the account
	// isn't out of anything (demanded). Antigravity's "exhausted your
	// capacity on this model" is its quota, so capacity alone isn't one.
	demandWords = lazyre.New(`(?i)high demand|(?:heavy|high|unusually high|increased) (?:load|traffic|volume)|experiencing (?:high|heavy|unusually high|increased) (?:demand|load|traffic|volume)|(?:at|over) capacity|capacity (?:issues?|constraints?)|(?:servers?|service|system|model) (?:is |are )?(?:currently |temporarily )?(?:busy|overloaded)|\boverloaded\b|try again shortly|服务器?(?:繁忙|忙碌)|系统繁忙|负载(?:过高|较高|已满)|访问(?:量|人数)?过(?:多|大)`)
	// originGuess: a CDN's guess, in its own error page, at why the server
	// behind it failed: Cloudflare's 502 "The origin web server returned an
	// invalid or incomplete response to Cloudflare. This typically
	// indicates the origin is overloaded or misconfigured." (HeavenZhi on
	// X, #10287, a relay's DeepSeek behind it). The relay's server broke a
	// reply once; no vendor said it is too busy. Read as an overload, the
	// lone provider wasn't asked again in place, rested on the overload
	// ladder, and the requests after it were answered "(overloaded: not
	// asked again before …)" without one try (holdsFor). Not words
	// that say overloaded (demanded, saidOverloaded): the 502 is a busy
	// moment as any other's (busyStatus)
	originGuess = lazyre.New(`(?i)\bthe origin(?: web)?(?: server)? (?:is|was|may be|might be|could be|seems to be|appears to be) (?:\w+ )?overloaded\b`)
	// spentSaidWords say an account is out of what it pays for: its balance
	// (brokeWords) or its allowance used up, which a moment doesn't mend,
	// busy words beside them or not
	spentSaidWords = lazyre.New(`(?i)quota|usage.?limit|limit.?reached|(?:hit|reached) your .*limit|limit.{0,24}resets|out of budget|budget.{0,32}(exceeded|exhausted)|` + allowanceSpent + `|额度|用量|套餐|限额|使用上限`)
	// cutWords: a plugin's own error for the turn its upstream's stream
	// died mid-call: the model wrote its tool call as text, the text
	// stopped before the call was whole, and the plugin ends the turn as a
	// failure "the gateway can retry or fail over" — its words, shared by
	// the plugins that read text-form calls (magpie-community/plugins#38,
	// packages/trae and packages/qoder's CUT_SHORT; #2873). The Qoder
	// plugin's NAMELESS is one too: qfmodel began a native tool call and
	// never named it, twice, before anything of the reply was given — the
	// model's glitch, not the account's, and asked again it mostly answers
	// (magpie-community/plugins#579)
	cutWords = lazyre.New(`(?i)tool call, written as text, was cut short|native tool call has no name; it is not sent on as a tool`)
)

// Why a candidate failed, as rest tells it.
const (
	failCredit = provider.FailCredit
	failQuota  = provider.FailQuota
	failRate   = provider.FailRate
	failOther  = provider.FailOther
	failAuth   = provider.FailAuth
	// failCanceled: the agent went away before the answer came
	failCanceled = "canceled"
	// failForeign: the conversation's reasoning, or another item's sealed
	// copy, was sealed by another account, and is sent again without it
	failForeign = "foreign"
	// failFloor: the request asked for a shorter reply than the provider
	// gives, and is sent again asking for the least it takes
	failFloor = "floor"
	// failSight: the model turned an image away (imageRefused), and is
	// asked again with the request's images described (refuseSight), or
	// with a tool's or an earlier turn's omitted, or the next is asked
	failSight = "sight"
	// failToolImages: the model turned away an image in a tool's output
	// (toolImageRefused), and is asked again with the tool's images in a
	// user turn after it (refuseToolImages)
	failToolImages = "toolimages"
	// failVerify: the account must be verified with its vendor (Google's
	// VALIDATION_REQUIRED) before it is served again
	failVerify = "verify"
	// failRefused: the vendor's safety filter refused the request before
	// anything was said (#248) — the next one is asked, and nobody rests
	failRefused = "refused"
	// failShape: the vendor couldn't read the request's shape (#350) — the
	// next one is asked, and nobody rests
	failShape = "shape"
	// failPrompt: the vendor turns away the agent's system prompt, as
	// WorkBuddy's "unapproved channel" does Claude Code's — the next one is
	// asked, its own mates last, and nobody rests
	failPrompt = "prompt"
	// failEffort: the account's plan doesn't take the reasoning level
	// asked for (#520) — another account is asked, and nobody rests
	failEffort = "effort"
	// failProxy: the proxy magpie sends through (its own setting, the
	// *_PROXY variables, the system's) didn't take the connection (#381),
	// the network closed each new connection before the request went
	// out (errClosedUnsent), or a box between mangled the TLS stream
	// under it (recordWords) —
	// nothing reached the vendor, so the next one is asked, and nobody rests
	failProxy = "proxy"
	// failOffline: this computer had no network (offline.go) — nothing
	// reached the vendor, so the next one is asked, and nobody rests
	failOffline = "offline"
	// failUnreached: a subscription account's request got no reply, its
	// connection to the vendor's host broken or never made (unreached.go)
	// — the way there failed, not the account, so nobody rests; the same
	// one is asked again once, then those that go another way
	failUnreached = "unreached"
	// failOverflow: the conversation is too long for the member's model
	// (#700) — another member, with room for it, is asked, and nobody rests
	failOverflow = "overflow"
	// failRoom: the window held the prompt but not the reply asked for
	// with it — the same one is asked again for the reply the window has
	// left, and nobody rests — or the reply asked for had no room for more
	// than its reasoning, and it is asked again for more (voidTurn)
	failRoom = "room"
	// failSlow: the member hadn't begun its reply when its group's
	// FirstToken ran out, nothing of it sent — the next is asked. Once,
	// nobody rests, as a long prompt is slow anywhere; again and again on
	// one account's model, that model rests there (restSlow)
	failSlow = "slow"
	// failLoop: the reply was ended stuck in a loop (#1359) — the agent
	// is told, and nobody rests, as the model, not the account, looped
	failLoop = "loop"
	// failRestricted: the vendor restricted the account itself (WorkBuddy's
	// 403 11140, "账号存在异常行为，已被限制使用", #1849) — the next is
	// asked, and it rests restrictedRest, until the vendor lifts it. A
	// 403 that says the account is not active is read so (accountInactive)
	failRestricted = provider.FailRestricted
	// failCut: a plugin ended the turn on purpose — its upstream's stream
	// died mid-call, and the tool call it was reading, written as text,
	// can't go on as the answer (plugins#38: the turn ends as an error
	// "the gateway can retry or fail over"). The cut isn't the account's
	// doing: the request is asked again, and nobody rests (#2873)
	failCut = "cut"
	// failLocalCapacity: magpie's own local plugin host could not admit the
	// call within its wait because all local call/stream slots were occupied
	// (#10946) — nothing reached the provider, so nobody rests
	failLocalCapacity = "local_capacity"
	// failRuntime: the Bun magpie's plugins run on isn't on this computer
	// yet, still downloading or its download failed (plugin.BunNotReadyError,
	// #11615) — nothing reached the provider, so nobody rests
	failRuntime = "plugin_runtime"
)

// pluginHostNoRoom reports whether a failed reply is magpie's own local plugin
// host refusing admission (plugin.ErrTooManyCalls, #10946): never the
// provider's fault, never triggers a provider cooldown or overload rest.
func pluginHostNoRoom(status int, body []byte) bool {
	return status == http.StatusServiceUnavailable && bodyHas(body, plugin.ErrTooManyCalls.Error())
}

// pluginHostFail is why magpie's own plugin host didn't take a call, "" for
// any other failed reply: no slot free (failLocalCapacity), or no Bun to run
// on yet (failRuntime). Every plugin's account would have met the same, and
// no vendor was asked, so none rests for it.
//
// Read as the account's own 502, a Bun being downloaded again rested each
// WorkBuddy account in turn, and they were still set aside once it was there
// (#11615: ~/.cache cleared, the download at 35 KB/s).
func pluginHostFail(status int, body []byte) string {
	switch {
	case pluginHostNoRoom(status, body):
		return failLocalCapacity
	case status == http.StatusServiceUnavailable && bodyHas(body, plugin.BunNotReadyWords):
		return failRuntime
	}
	return ""
}

// pluginHostErr is pluginHostFail for the error itself, before it is a reply.
func pluginHostErr(err error) bool {
	var noBun *plugin.BunNotReadyError
	return errors.Is(err, plugin.ErrTooManyCalls) || errors.As(err, &noBun)
}

// loopErrType is the usage log's ErrType for a reply ended for looping
// (#1359), told apart from what vendors call their errors.
const loopErrType = usage.LoopErrType

// reloopedError is a try's error once its reasoning was found stuck in a
// loop before it said anything, and it was let go for the request to ask
// again (#2436).
const reloopedError = "the model's reasoning was stuck in a loop before it said anything; asked again"

// proxyDown is the error Go gives when the proxy itself can't be reached,
// over HTTP (proxyconnect) or SOCKS (socks connect).
var proxyDown = lazyre.New(`proxyconnect |socks connect `)

// recordWords are Go's TLS words for a stream a box between mangled: a
// record that fails its MAC, or a header that is no record's. The connection
// is dead, and the vendor never read a request it could answer. netproxy's
// recordError reads the same words from an error to speak HTTP/1.1 to the
// host after one.
//
// A plugin's fetch says the same in Bun's words: from Bun 1.4.4 any TLS
// error on a connection, a record mangled mid-reply as much as a server
// that doesn't speak TLS, is "EPROTO: The TLS handshake failed. Does the
// server speak TLS on this port?", where 1.4.3 said ECONNRESET. A Devin
// reply broken off so (buaoye on Discord) rested the account as its own
// failure. Node says EPROTO for a TLS record error too; Go never does, so
// recordError needs no such word.
var recordWords = lazyre.New(`bad record MAC|received record with version|oversized record received|\bEPROTO\b`)

// hasFoldASCII reports whether b contains the lowercase ASCII needle in
// any ASCII case, with zero allocation.
func hasFoldASCII(b []byte, needle string) bool {
	n := len(needle)
	if n == 0 {
		return true
	}
	if len(b) < n {
		return false
	}
	lo, hi := needle[0], needle[0]
	if lo >= 'a' && lo <= 'z' {
		hi = lo - 'a' + 'A'
	}
	for i := 0; i <= len(b)-n; {
		j := bytes.IndexByte(b[i:len(b)-n+1], lo)
		k := -1
		if hi != lo {
			k = bytes.IndexByte(b[i:len(b)-n+1], hi)
		}
		switch {
		case j < 0 && k < 0:
			return false
		case j < 0:
			j = k
		case k >= 0 && k < j:
			j = k
		}
		i += j
		if foldIs(b[i:i+n], needle) {
			return true
		}
		i++
	}
	return false
}

// foldIs says b is w (lower case ASCII) in any case.
func foldIs(b []byte, w string) bool {
	if len(b) != len(w) {
		return false
	}
	for k := range len(w) {
		if c := b[k] | 0x20; c != w[k] {
			return false
		}
	}
	return true
}

// Keep structured reads on the vendor's body. Matching uses the bounded
// sample with escaped strings decoded and the plugin's gloss removed.
type errorText struct {
	raw    []byte
	body   []byte
	sample []byte
	words  []byte
	code   int
	reason string
}

func readError(raw []byte) errorText {
	body := errorPayload(raw)
	sample, words := provider.ErrorSample(body)
	return errorText{raw: raw, body: body, sample: sample, words: words}
}

func wordsOf(body []byte) []byte {
	return readError(body).words
}

// carriedStatus is the status an error a reply carried under a success
// status stands for: an `error` event, or a `{"error":{…}}` body, sent
// with HTTP 200, is read as streamStatus reads an error in a stream, so
// it fails as the same error would with its real status. Read as the
// 200 it came with, OpenAI's "Rate limit reached for gpt-6.1-sol … on
// tokens per min (TPM) … Please try again in 6ms." held usedUpWords'
// "limit reached" and rested the account as out of quota (monater on
// Discord), where its 429 is a minute's rate limit. The status the error
// object names for itself comes first (#4855: a plugin's in-stream frame
// is the only place its runtime can say one); words streamStatus doesn't
// know (its 502) keep the 200, and read as before; any other status is
// the reply's own, but for a relay's 5xx saying its accounts' allowance is
// used up (poolSpent), which is a 429, and a 400 refusing the API key
// (keyRefused), which is a 401.
func (e errorText) carriedStatus(status int) int {
	if status >= 500 && poolSpent.Match(e.words) {
		return http.StatusTooManyRequests
	}
	if keyRefused(status, e.sample) {
		return http.StatusUnauthorized
	}
	if status < 200 || status >= 400 {
		return status
	}
	if said := namedStatus(e.sample); said != 0 {
		return said
	}
	if said := streamStatusWords(string(e.words), e.words); said != http.StatusBadGateway {
		return said
	}
	return status
}

// failure says why a reply failed, from what the vendor said: never from
// the request a relay echoes in its error (provider.Unechoed).
func failure(status int, body []byte) string {
	e := readError(body)
	return e.failure(status)
}

func (e *errorText) failure(status int) string {
	return e.causeAt(e.carriedStatus(status))
}

// A stream may name a different status after the response has started (#4855).
func (e *errorText) causeAt(status int) string {
	if e.reason == "" || e.code != status {
		e.code, e.reason = status, failureWords(status, e.sample, e.words)
	}
	return e.reason
}

func failureWords(status int, raw, body []byte) string {
	if why := pluginHostFail(status, raw); why != "" {
		return why
	}
	if status == http.StatusBadGateway && (proxyDown.Match(raw) || recordWords.Match(raw) || bodyHas(raw, closedUnsentWords) || bodyHas(raw, stalledWords) || bodyHas(raw, egress.HeldWords)) {
		// the proxy didn't take the connection, the network closed each new
		// one before the request was sent (errClosedUnsent), or a box
		// between mangled the TLS stream under it (recordWords): nothing
		// the vendor could read reached it, and the account is as good as
		// it was. Read as the account's failure, it rested ChatGPT accounts
		// whose window was full till the window renewed, days off, shown as
		// "502 · 失败" (dealyang_ on X). A Claude request magpie held for
		// its way out's region (egress.Hold) never left either, nor one of a
		// visitor's comment held from a subscription (heldFromVisitors)
		return failProxy
	}
	if status == 401 || status == 403 {
		if _, ok := provider.Verification(raw); ok {
			return failVerify
		}
	}
	switch {
	case status >= 400 && historyRefusedWords.Match(body):
		// the request's history turned away as not the one the vendor
		// signed (historyRefused): whatever else the body says, it is no
		// account's credit, quota or rate. Read after the credit words,
		// the bridge's 500 with ~590KB of the session echoed in it read as
		// out of credit on the Routing page (_iryssss on X, v0.1.6858)
		return failOther
	case bodyHas(body, claudeTUIErrLead):
		// magpie's own error for Claude Code's interactive mode refusing
		// or failing to start: its quoted TUI screen can mention a usage
		// limit (such as the cold-resume dialog's "5-hour usage limit"),
		// which is not an account out of quota, credit, or rate-limited
		return failOther
	case cutWords.Match(body):
		// a plugin ended the turn on purpose: its upstream's stream died
		// mid-call, and the call it was reading isn't the answer
		// (plugins#38). The cut is transient and nobody's fault — the next
		// answer mostly isn't one — so the request is asked again, and
		// nobody rests (#2873)
		return failCut
	case provider.RestrictionSaid(status, body):
		return failRestricted
	case overflowed(status, body):
		// Kimi's "exceeded model token limit" is the conversation's
		// length, not the plan's
		return failOther
	case demandRefused(status, body):
		// the vendor too busy for anyone just now, whatever else it says
		// ("or upgrade to a monthly subscription for priority access"):
		// its moment, not the account out of credit or quota (煮酒 on
		// Discord, 12-07). A 429 is a rate limit's short rest; any other
		// status rests the model a moment (vendorOverloaded)
		if status == http.StatusTooManyRequests {
			return failRate
		}
		return failOther
	case status == 402 && usedUpWords.Match(body) && !creditWords.Match(body) && !bodyHas(body, "insufficient_quota"):
		// a 402 that says a usage limit and nothing of money is out of
		// quota, not of credit: Factory's "You've reached your weekly
		// standard usage limit (resets in …). Switch to Droid Core …" is
		// Standard's pool, which counts some models only, and read as the
		// account out of credit it rested Droid Core with it (#1979)
		return failQuota
	case status == 402, creditWords.Match(body) && (status != 429 || brokeWords.Match(body)),
		bodyHas(body, "insufficient_quota") && !minuteRate(body):
		return failCredit
	case status == 429 && provider.HasResetTime(body):
		// out until the time it names, in whichever language it said so:
		// WorkBuddy's Chinese refusal read as out of quota (用量), its
		// English one as a rate limit, and each rested its own fallback
		// (#1669). Zhipu's 1308 and 1310 name theirs without a zone
		// (zhipuResets): through its Anthropic endpoint, typed
		// rate_limit_error, "[1308][已达到 5 小时的使用上限。您的限额将在 …
		// 重置。]" read as a rate limit, so no reading of the key's windows
		// lifted it, and a window reset on Zhipu's side was refused here
		// till the old time (#3013, ColinWOoOOooo on X). A date written
		// in words too (resetsDated): Token Harbor's "period starts on 8 Dec
		// 2026 at 12:56 UTC" read as a minute's rate limit (Boss_Xiaoyin)
		return failQuota
	case concurrentLimit(status, body):
		// too many requests in flight at once (such as Kimi Code's 403
		// access_terminated_error "You've reached your concurrent request
		// limit…"): transient like a rate limit, not a plan's quota spent
		return failRate
	case status == 429 && minuteRate(body):
		// a limit per minute, whatever it calls itself: back in a
		// minute, not a plan used up (minuteWords)
		return failRate
	case status == 429 && shortBurstRate(body):
		// a short-window usage/traffic spike ("短时间内使用量较高，请稍后再试",
		// #10845): its "使用量" contains "用量" (plannedWords/usedUpWords), but
		// with no reset time, balance or plan-limit words beside it, it is a
		// transient rate limit, not an exhausted quota
		return failRate
	case status == 429 && !creditWords.Match(body) && backSoon(body):
		// back within a wait a provider's patience can cover, as it says
		// itself, whatever else it says: a LAN aggregator's "Usage has
		// exceeded the frequency limit. … Your usage limit for the
		// original model will reset in 1 minutes." read as a plan used up
		// ("usage limit") and went to the agent at once, never waited
		// for (zoecats on Discord). A limit that says it is back in
		// hours stays out of quota below
		return failRate
	case status == 429 && rateWords.Match(body) && !plannedWords.Match(provider.WithoutURLs(body)):
		return failRate
	case status >= 500 && quotaCodes.Match(body), status < 500 && usedUpWords.Match(body), status == 429 && plannedWords.Match(body):
		return failQuota
	case status == 429:
		return failRate
	case provider.AccountInactive(status, raw):
		// the account's, not the request's, so a mate saying it too takes
		// back no rest (forbiddenAlike). Read last: a body that also says
		// its credit, quota or rate is that, as before
		return failRestricted
	}
	return failOther
}

// concurrentLimit says a 403 or 429 refusal is a concurrency cap on
// in-flight requests (concurrentWords), not a longer usage window or a
// spent balance.
func concurrentLimit(status int, w []byte) bool {
	if status != http.StatusForbidden && status != http.StatusTooManyRequests {
		return false
	}
	w = provider.WithoutURLs(w)
	return concurrentWords.Match(w) && !creditWords.Match(w) && !brokeWords.Match(w) &&
		!provider.HasResetTime(w) &&
		!concurrentLongWords.Match(w)
}

// minuteRate says a 429's words name a limit per minute or less
// (minuteWords), and nothing longer or spent beside it: no longer window
// (provider.LongLimitWords), no balance spent (brokeWords). Words in a link don't
// count. A body carrying the quota code insufficient_quota reads here
// too when its words say a rate: SenseNova's token-plan gateway answers
// its throttle with the code beside the type rate_limit_error and the
// message "inference exceeds tpm/rpm limit" over a pool half up — read
// from its body it was out of credit, from the words magpie gave the
// agent a rate limit, and the same text was both the same day (#5006).
// The code is the gateway's throttle code, not its balance: OpenAI's own
// out-of-credit (its message names no rate) reads credit as before.
func minuteRate(body []byte) bool {
	body = provider.WithoutURLs(body)
	return minuteWords.Match(body) && !provider.LongLimitWords.Match(body) && !brokeWords.Match(body)
}

// shortBurstRate says a 429's words name a short-window usage or traffic
// spike (shortBurstWords), not a balance spent or a plan's allowance used
// up. The phrase itself is stripped before checking plan/long words so its
// "使用量" isn't mistaken for a plan's "用量", while any real quota, reset
// or balance wording beside it still wins.
func shortBurstRate(body []byte) bool {
	if !shortBurstWords.Match(body) {
		return false
	}
	rest := shortBurstWords.ReplaceAll(provider.WithoutURLs(body), nil)
	return !brokeWords.Match(rest) && !creditWords.Match(rest) && !plannedWords.Match(rest) && !provider.LongLimitWords.Match(rest)
}

func (e *errorText) failureOf(c *candidate, status int) string {
	reason, _ := e.causeFor(c, e.carriedStatus(status))
	return reason
}

func (e *errorText) causeFor(c *candidate, status int) (string, provider.Throttle) {
	if status >= 400 && historyRefusedWords.Match(e.words) {
		return failOther, provider.NoThrottle // the request's history, before any vendor's own words
	}
	if reason, throttle := c.p.Refusal(status, e.sample, e.words); reason != "" {
		return reason, throttle
	}
	f := e.causeAt(status)
	if f == failOther && unreached(c, status, e.words) {
		return failUnreached, provider.NoThrottle
	}
	return f, provider.NoThrottle
}

// A monthly allowance without a reset date is checked at most a day
// after its renewal (Copilot plugins#2123, Vercel Token Pass).
var monthlyQuotaLadder = []time.Duration{quotaRest, time.Hour, 4 * time.Hour, 12 * time.Hour, 24 * time.Hour}

// Only an expired rest advances the backoff. Concurrent refusals of
// the same account in one window share its delay.
func monthlyBackoff(c *candidate, now time.Time) (time.Duration, int) {
	n := 1
	restingUntil.Lock()
	for _, id := range []string{c.restKey(), c.restID()} {
		prev, ok := restingUntil.note[id]
		if !ok || prev.Why != failQuota || prev.By != "quota" || prev.Failures == 0 {
			continue
		}
		if until, had := restingUntil.m[id]; had && now.Before(until) {
			n = max(n, prev.Failures)
		} else if had {
			n = max(n, prev.Failures+1)
		}
	}
	restingUntil.Unlock()
	n = min(n, len(monthlyQuotaLadder))
	return monthlyQuotaLadder[n-1], n
}

// modelMoment is the rest of a failure that is the model's moment, not the
// account's (WorkBuddy's 400 11133, ModelUnavailable, #8096; its queue,
// ModelQueued, #11492): the account is
// as good as it was, so none is set aside and the failure counts nowhere.
func modelMoment(why string, status int, now time.Time) Rest {
	return Rest{Why: why, Status: status, By: "off", Until: now}
}

// Rest is why a candidate sits out after a failure, and until when.
type Rest struct {
	Why    string    `json:"why"`    // failCredit, failQuota, failRate, failOther
	Status int       `json:"status"` // what it answered
	Until  time.Time `json:"until"`
	// By is what set how long: "credit" (half an hour, a key longer each
	// time again: creditLadder), "retry-after" (the
	// vendor's own headers), "resets" (the time Claude Code gave), "window"
	// (the allowance window it filled renews), "quota" (no word of when),
	// "cooldown" (a minute), "backoff" (longer each time it fails again,
	// or is rate limited again as soon as it is back), "restricted" (the
	// vendor restricted the account: two hours, or until lifted by hand),
	// "disabled" (the vendor disabled the account for its terms, Vendor
	// names it: until the user acts, disabledRest), "ineligible" (OpenAI
	// won't let a ChatGPT API account share its plan, Provider.PlanIneligible:
	// until the user acts, disabledRest),
	// "turned-away" (xAI refused the account three requests in a row, or
	// denied it its chat endpoint: a quarter of an hour, twice as long each
	// time again, not asked meanwhile; Failures how many in a row,
	// restTurnedAway),
	// "off" (no rest: the refusal is the request's or the setup's, not the
	// account's), "once" (no rest: an account a
	// provider keeps at once failed a 5xx the first time in a row, its
	// failure counted; keepAtOnce), "rate-off" (no rest: rate limited,
	// nothing says its quota is used up, and its provider rests only for
	// that, provider.RateRestOff), "suspended" (an Azure key that
	// answered before refused 401: a day, or until its probe answers),
	// "overloaded" (its vendor too busy for the model: from 30s, twice as
	// long each spell again up to 10 minutes, Failures the spells in a
	// row; restOverload), "plan" (the account's plan doesn't have the
	// model: from half an hour up to a day, Failures how many times in a
	// row, or until the plan is read as another; planLacks).
	By       string `json:"by"`
	Failures int    `json:"failures,omitempty"` // in a row, for a backoff
	// Conversations: how many are held from it, By "conversation"
	// (ConversationHoldsUnder)
	Conversations int `json:"conversations,omitempty"`
	// Key is what it rests by, for the app to lift the rest (Unrest)
	Key string `json:"key,omitempty"`
	// Model: the one model resting, when the account or key still
	// answers its others (a pooled allowance, a model it doesn't serve);
	// "" for the account or key as a whole. The app shows the rest on
	// that model's rows only (#1960: Antigravity's Claude & GPT pool used
	// up showed gemini-3.8-flash, in a pool of its own, as out too).
	Model string `json:"model,omitempty"`
	// Link: where the vendor said to verify the account, for failVerify
	Link string `json:"link,omitempty"`
	// Vendor: who disabled the account, for a "disabled" rest ("Google"),
	// for its row to say so
	Vendor string `json:"vendor,omitempty"`
	// Probed: a key resting after an outage that names no time (a 5xx, its
	// vendor unreachable) is asked again in the background, and its rest
	// lifted as soon as it answers (rest_probe.go)
	Probed bool `json:"probed,omitempty"`
	// Error: what the vendor said, for the app to show beside "failed"
	// (GanHei37443 on X: three WorkBuddy accounts each "failed · back in
	// 16s", and nothing on the row said why)
	Error string `json:"error,omitempty"`
	// Rate: the vendor called it a rate (frequency) limit and named when
	// it lifts (rateUntilSaid). It rests as out of quota until then, and
	// the app says rate limited, not quota used up: WorkBuddy's "您的使用
	// 量已超出频率限制，将在 … 重置，您也可以切换其他模型继续使用" rests
	// one model of an account with credits left (taoxiaoxin on Discord)
	Rate bool `json:"rate,omitempty"`

	// the subscription account resting, when it is one; agent "" and its
	// provider.KeyAllowanceID for a key out of its own windows
	agent, user string
	said        string    // the error it gave, for a failVerify held
	hold        time.Time // until when a failVerify is answered without asking
	// a key out of its allowance or credit for as long as magpie guessed,
	// the vendor and the user naming no time, is held (holdsFor) once it
	// was refused so twice in a row, not on the first refusal (first),
	// and asked again from askAt, a minute on: zoecats on Discord, a local
	// aggregator's "quota exhausted" for the moment it switched upstreams
	// held every request for 15 minutes or more
	first bool
	askAt time.Time
	// unserved: the vendor said it doesn't serve this model on this key or
	// account (modelRefused, codeAssistModelMissing). Held after a second
	// refusal in a row (holdsFor, first), so a client retrying a dead
	// model doesn't hammer the vendor on every retry (AlanOpsLab,
	// plugins#2780: 29 404 INVALID_MODEL_ID calls in a minute).
	unserved bool
	// unsaid: one model of a key limited in words that don't say whose
	// limit it is (unsaidLimit). While it rests, another model of the key
	// refused so too rests the key.
	unsaid bool
	// there: another computer's magpie refused one of its models
	// (remoteModelRest). It routes that model there and holds its own
	// rests, and what it serves under a name can change at any moment (a
	// group moved to another vendor), so its refusal out of quota or
	// credit is never given again here without asking it (holdsFor):
	// asked, it answers from its own hold at once, or from what it serves
	// now
	there bool
	// out, outHeader: a ChatGPT account's refusal as the backend gave it
	// (codexOutRefusal) and its x-codex-* windows, for a turn held on it
	// (holdsFor) to be told as Codex is told on its own sign-in
	out       []byte
	outHeader http.Header
}

// asksAt is when r, a key's rest out of its allowance or credit, has it
// asked again: at once after its first refusal, a minute on when magpie
// guessed how long it is out, else when it is back. Any other rest asks
// when it ends.
func (r Rest) asksAt(now time.Time) time.Time {
	switch {
	case r.first:
		return now
	case !r.askAt.IsZero() && r.askAt.Before(r.Until):
		return r.askAt
	}
	return r.Until
}

// renewed lifts the rests of a subscription account whose windows were
// just started again, as a reading of them (Allowances) finds one it was
// full in full no more: out of quota no longer. Only its rests out of
// quota, or failed with a window full ("window"), are lifted, and a
// ChatGPT account's out of its credits, which it needs no more with its
// window back; and of them only what no vendor gave the time of: a
// refusal's own word ("resets", "retry-after") stands till a window truly
// starts again (restarted), or a reset is spent — not till a reading
// merely finds the window less than full, which the vendor's usage can
// say while its own refusal stands, and lifted on that the account was
// tried and refused again every few minutes till its reset (#2718). One
// for a rate limit, another's credit or a verification stays. Told agent
// "", it is a key (provider.KeyAllowanceID) whose windows a reading found
// full no more — its limit raised, or its usage reset — and its rest out
// of them is lifted; a key's other rests aren't noted by it.
func renewed(agent, user string) {
	liftRests(agent, user, false)
}

// eased has the rests out of quota (or a ChatGPT account's credit, as
// liftRests) that a vendor gave the time of asked once again
// (askOnRenewalLocked) when a reading finds room for the rest's model
// that the reading before didn't show: the account's window clearly
// roomier, though not renewed by renewed's rule (a plan upgraded, or a
// reset moved sooner, with no reading having found the window full
// first), or a reading the user asked for of an account routing reads
// nothing of (agy-cli's). mayne_wong on X: an agy-cli account refused
// till a reset 115h on, its plan upgraded, answered that refusal locally
// till magpie restarted. A rest of a model the reading still finds full
// is not asked; nothing is lifted: refused again, the new rest holds as
// the vendor says.
func eased(agent, user string, room func(model string) bool) {
	restingUntil.Lock()
	defer restingUntil.Unlock()
	now := time.Now()
	for k, r := range restingUntil.note {
		if !easedAsks(r, agent, user) || !room(r.Model) {
			continue
		}
		askOnRenewalLocked(k, r, now)
	}
}

// easedAsks is whether r is a rest of user of agent that an eased reading
// with room for its model asks again: out of quota (or a ChatGPT
// account's credit), till a time the vendor gave, or another account's
// out of its credit on creditLadder (creditAsked).
func easedAsks(r Rest, agent, user string) bool {
	return r.agent == agent && strings.EqualFold(r.user, user) && ((r.Why == failQuota || r.Why == failCredit && agent == "codex") && (r.By == "resets" || r.By == "retry-after") || creditAsked(r))
}

// accountCredit says r, c's rest, is an account's out of its credit on
// creditLadder: a subscription's or a plugin's account other than a
// ChatGPT one, whose credit comes back with its plan (chatgptCreditRest).
func accountCredit(c *candidate, r Rest) bool {
	a := c.p.Account
	return a != nil && a.UsageAgent() != "codex" && ladderRest(r) && !r.there
}

// creditAsked says r is an account's rest out of its credit on
// creditLadder (accountCredit), which a reading of the account's windows
// finding it renewed or roomier has asked once again (askOnRenewalLocked)
// rather than lifted: a top-up or a new package reads so, and so does a
// window of the plan renewing while the credit is still spent, which an
// account refused again pays for with one try, its rung kept.
func creditAsked(r Rest) bool {
	return r.agent != "" && r.agent != "codex" && ladderRest(r) && !r.there
}

// restarted lifts what a reading's word alone may not: the rests the
// vendor itself gave the time of. Told as renewed is, when a window
// stands started again in fact, or a reset was spent.
func restarted(agent, user string) {
	liftRests(agent, user, true)
	if agent == "codex" {
		liftCodexHold(user)
	}
}

// liftRests lifts an account's rests out of quota, or of a window read
// full: those no vendor timed by renewed's word alone, and those it did
// only by restarted's.
func liftRests(agent, user string, vendorTill bool) {
	defer saveDropped() // after the lock is let go
	restingUntil.Lock()
	defer restingUntil.Unlock()
	now := time.Now()
	for k, r := range restingUntil.note {
		if r.agent == agent && strings.EqualFold(r.user, user) && creditAsked(r) {
			// asked again, not lifted (creditAsked)
			askOnRenewalLocked(k, r, now)
			continue
		}
		if r.agent != agent || !strings.EqualFold(r.user, user) || !(r.Why == failQuota || r.By == "window" || r.Why == failCredit && agent == "codex") {
			continue
		}
		if timed := r.By == "resets" || r.By == "retry-after"; vendorTill != timed {
			if timed && r.Why != failRate {
				askOnRenewalLocked(k, r, now)
			}
			continue
		}
		delete(restingUntil.m, k)
		delete(restingUntil.note, k)
		liftedLocked(k, now)
	}
	dropOver(agent, user, now, func(n LimitNotice) bool { return vendorTill == !n.Until.IsZero() })
}

// windowMoved ends an account's rests out of quota till a time the vendor
// gave when that time is one of was, the resets of windows a reading has
// just found started again (provider.OnMoved): the refusal was for a window
// that has ended, whatever it was last read at. A rest till another time
// stands, to be asked again once at most (eased).
func windowMoved(agent, user string, was []time.Time) {
	named := func(until time.Time) bool {
		return slices.ContainsFunc(was, func(t time.Time) bool { return provider.SameReset(t, until) })
	}
	if agent == "codex" {
		liftCodexHoldTill(user, named)
	}
	defer saveDropped() // after the lock is let go
	restingUntil.Lock()
	defer restingUntil.Unlock()
	now := time.Now()
	for k, r := range restingUntil.note {
		if r.agent != agent || !strings.EqualFold(r.user, user) || !(r.Why == failQuota || r.Why == failCredit && agent == "codex") {
			continue
		}
		if !(r.By == "resets" || r.By == "retry-after") || !named(restingUntil.m[k]) {
			continue
		}
		delete(restingUntil.m, k)
		delete(restingUntil.note, k)
		liftedLocked(k, now)
	}
	dropOver(agent, user, now, func(n LimitNotice) bool { return !n.Until.IsZero() && named(n.Until) })
}

// askOnRenewalLocked has a rest the vendor gave the time of, out of quota
// or credit, asked again once, without lifting it, when a reading of its
// windows finds the one it was out of full no more while the time the
// vendor named still stands: a reset bought on the vendor's side (Zhipu's
// 重置卡, RookieRicardoR on X) renews the window there, and every request
// was answered with the refusal till the time it named, the vendor never
// asked. The rest stands (#2718: the vendor's usage can say less than full
// while its refusal does too), so a pick that keeps off a resting account
// still does; only the hold is let go (asksAt), for the next request to
// ask. Once for each time the vendor named: refused again with the same
// time, the new rest holds till it, whatever readings say, as before.
func askOnRenewalLocked(k string, r Rest, now time.Time) {
	until, ok := restingUntil.m[k]
	if !ok || !now.Before(until) || restingUntil.renewAsked[k].Equal(until) {
		return
	}
	if restingUntil.renewAsked == nil {
		restingUntil.renewAsked = map[string]time.Time{}
	}
	for x, t := range restingUntil.renewAsked {
		if !now.Before(t) {
			delete(restingUntil.renewAsked, x)
		}
	}
	restingUntil.renewAsked[k] = until
	r.first, r.askAt = false, now
	restingUntil.note[k] = r
}

// creditsKnown lifts the rests out of its allowance of a ChatGPT account
// found to go on past it on credits (provider.OnCredits), whatever time
// the refusal named: a turn turned away before magpie knew of the credits
// — bought once the plan ran out, or its reading failed or not come yet —
// rested the account until its window renewed, days on, while Codex by
// itself goes on on them (@123xtv03k on X). A rate limit's rest, or one
// out of the credits themselves, stands; so does Codex's own hold of a
// relayed turn for them. A plugin's account is lifted the same way, once
// its plugin says it goes on past a used-up window on credits (a Kiro
// month used up while a bonus has credits left): rested until the month
// renewed, it sat out the bonus Kiro would have spent.
func creditsKnown(agent, user string) {
	if agent != "codex" && !strings.HasPrefix(agent, "plugin:") {
		return
	}
	restingUntil.Lock()
	now := time.Now()
	for k, r := range restingUntil.note {
		if r.agent != agent || !strings.EqualFold(r.user, user) || !(r.Why == failQuota || r.By == "window") {
			continue
		}
		delete(restingUntil.m, k)
		delete(restingUntil.note, k)
		liftedLocked(k, now)
	}
	restingUntil.Unlock()
	saveDropped()
	codexHolds.Lock()
	if h, ok := codexHolds.m[strings.ToLower(user)]; ok && h.why == failQuota {
		delete(codexHolds.m, strings.ToLower(user))
	}
	codexHolds.Unlock()
}

func init() {
	provider.OnRenewed(renewed)
	provider.OnStarted(restarted)
	provider.OnEased(eased)
	provider.OnMoved(windowMoved)
	provider.OnCredits(creditsKnown)
}

// staleAllowance is provider.StaleAllowance, swapped in tests.
var staleAllowance = provider.StaleAllowance

// codexMayBeUsedUp is provider.CodexMayBeUsedUp, swapped in tests.
var codexMayBeUsedUp = provider.CodexMayBeUsedUp

// awaitAllowance is provider.AwaitAllowance, swapped in tests.
var awaitAllowance = provider.AwaitAllowance

// allowanceWait is how long a quota rest made before the account's
// windows were read waits for a reading to narrow it (narrowWhenRead).
const allowanceWait = time.Minute

// narrowing counts the narrowWhenRead still waiting, for a test to wait on.
var narrowing sync.WaitGroup

// narrowWhenRead narrows an account's quota rest, made while its windows
// were unknown (a start, or a reading that failed), to the model alone
// once a reading says the model's pool is the one used up (#2036,
// Ziqi-Cui): Factory's Standard pool used up leaves Droid Core's models
// in. A reading that says nothing of pools, or none in time, leaves the
// account's rest as it is, and so does a rest lifted or made again since.
// It waits off the request, which has failed over already. await and
// read are awaitAllowance and allowances as they were when the rest was
// made: a test swaps them, and a goroutine an earlier test left reading
// the package vars raced the next test's swap (#8873).
func narrowWhenRead(c *candidate, r Rest, await func(context.Context, string, string) bool, read func(string) map[string]provider.Allowance) {
	defer narrowing.Done()
	ctx, done := context.WithTimeout(context.Background(), allowanceWait)
	defer done()
	if !await(ctx, r.agent, r.user) || !c.pooledIn(read, time.Now()) {
		return
	}
	id, rid := c.restKey(), c.restID()
	restingUntil.Lock()
	defer restingUntil.Unlock()
	if now, ok := restingUntil.note[id]; !ok || now.Why != failQuota || !restingUntil.m[id].Equal(r.Until) {
		return
	}
	delete(restingUntil.m, id)
	delete(restingUntil.note, id)
	r.Key, r.Model = rid, c.model
	if until, ok := restingUntil.m[rid]; !ok || until.Before(r.Until) {
		restingUntil.m[rid] = r.Until
		restingUntil.note[rid] = r
	}
}

// keyAllowance and staleKeyAllowance are provider.KeyAllowance and
// provider.StaleKeyAllowance, swapped in tests.
var (
	keyAllowance      = provider.KeyAllowance
	staleKeyAllowance = provider.StaleKeyAllowance
	// remoteSeat is provider.RemoteSeat, swapped in tests
	remoteSeat = provider.RemoteSeat
)

// RestOf is why what rests by key — a provider's id, or its id#key — is
// passed over now, while it is.
func RestOf(key string) (Rest, bool) { return restOf(key) }

// RestsUnder are the rests in force now of what rests by a key starting
// with prefix — a subscription's accounts by "<provider>@", each its own
// (provider@user) and each of its models' (provider@user/model) — with
// Key, and Model for a model's, filled in, soonest back first. The
// Providers page shows them on the account's row (maxleebeta on Discord:
// WorkBuddy's 429 "将在 … 重置" rested a model with credits left, and
// nothing there said so).
func RestsUnder(prefix string) []Rest {
	restingUntil.Lock()
	defer restingUntil.Unlock()
	now := time.Now()
	var out []Rest
	for k, until := range restingUntil.m {
		if !strings.HasPrefix(k, prefix) || !now.Before(until) {
			continue
		}
		r := restingUntil.note[k]
		r.Key, r.Until = k, until
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Rest) int {
		return cmp.Or(a.Until.Compare(b.Until), strings.Compare(a.Key, b.Key))
	})
	return out
}

// Unrest lifts the rest of what rests by key — an account just verified
// with its vendor, say — so the next request asks it again: rate limited
// with Sink on, it is no longer sent to the back of the order either.
// The lift is told to the Routing page (TraceState.Lifted), wherever it
// was asked for. False when it wasn't resting.
func (s *Server) Unrest(key string) bool {
	restingUntil.Lock()
	_, ok := restingUntil.m[key]
	kept := keptRest(restingUntil.note[key])
	delete(restingUntil.m, key)
	delete(restingUntil.note, key)
	liftedLocked(key, time.Now())
	restingUntil.Unlock()
	forgetLacks(key, true) // asked again, its models too (lacking)
	liftXAI(key)           // and what xAI refused on it (xaiRefusals)
	saveDropped()
	if kept {
		saveRests()
	}
	unsink(key)
	s.trace.lifted()
	s.lanes.signal() // a request waiting in a full lane may go to it now (waitMate)
	return ok
}

// UnrestAll lifts every rest of what rests by key: its own and each of its
// models' (restID, key/model). A key whose value was replaced (#1869) is
// asked again for all of them. It returns how many it lifted.
func (s *Server) UnrestAll(key string) int {
	restingUntil.Lock()
	n, now, kept := 0, time.Now(), false
	for k := range restingUntil.m {
		if k == key || strings.HasPrefix(k, key+"/") {
			kept = kept || keptRest(restingUntil.note[k])
			delete(restingUntil.m, k)
			delete(restingUntil.note, k)
			liftedLocked(k, now)
			n++
		}
	}
	liftedLocked(key, now)
	restingUntil.Unlock()
	forgetLacks(key, true)
	liftXAI(key)
	// and the notices of its models whose rests ended already
	for _, n := range LimitNoticesUnder(key + "/") {
		if dropNotice(n.Key) {
			noticesDropped.Store(true)
		}
	}
	saveDropped()
	if kept {
		saveRests()
	}
	unsinkAll(key)
	s.trace.lifted()
	s.lanes.signal() // a request waiting in a full lane may go to it now (waitMate)
	return n
}

func (r *Rest) restricted() bool {
	return r.said != "" && (r.Why == failRestricted || r.By == byTurnedAway)
}

// resetsAt is how long until a used-up subscription is back, as its
// refusal says: Claude Code's "usage limit reached|<unix>", ChatGPT's
// resets_at / resets_in_seconds, or a time written beside the word for
// coming back (resetsWritten). Zero when it doesn't say, and when only
// the request a relay echoes in its error says it (provider.Unechoed,
// #10873): that is the session's words, not the vendor's.
func resetsAt(body []byte, now time.Time) time.Duration {
	return readError(body).resetsAt(now)
}

func (e errorText) resetsAt(now time.Time) time.Duration {
	return provider.ResetDelay(e.body, e.words, now)
}

// heldClock is when a key or model held out of its allowance is asked
// again, as an error put in words says it. The agent reading it, or a
// Remote magpie's user, may be on another clock than this magpie's, so the
// offset goes with it: "20:12 UTC+8" today, else "Oct 16 09:00 UTC+8".
// Without it a magpie on UTC+8 said "not asked again before 17:12" to a
// user who couldn't tell whose 17:12 it was (Player on Discord). A time
// less than heldSeconds off has its seconds: WorkBuddy AI's limit back at
// 16:23:19 was answered "not asked again before 16:23" at 16:23:01 and on,
// which read as the account asked before its time (plugins#2668).
func heldClock(t, now time.Time) string { return heldClockIn(t, now, time.Local) }

// heldSeconds is how near a time heldClock says is for its seconds to be
// said too.
const heldSeconds = 10 * time.Minute

// heldClockIn is heldClock on the clock of loc.
func heldClockIn(t, now time.Time, loc *time.Location) string {
	t, now = t.In(loc), now.In(loc)
	clock := "15:04"
	if t.Sub(now) < heldSeconds {
		// a part of a second counts as one, as Retry-After has it
		t, clock = t.Add(time.Second-1).Truncate(time.Second), "15:04:05"
	}
	s := t.Format("Jan 2 " + clock)
	if y, m, d := t.Date(); now.Year() == y && now.Month() == m && now.Day() == d {
		s = t.Format(clock)
	}
	_, off := t.Zone()
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	z := fmt.Sprintf("UTC%s%d", sign, off/3600)
	if m := off % 3600 / 60; m > 0 {
		z += fmt.Sprintf(":%02d", m)
	}
	return s + " " + z
}

// soonest is the longest a refusal may say it is back in for a 429 to be
// a rate limit waited out, not a plan used up.
const soonest = 240 * time.Second

// backSoon says a refusal says it is back within soonest.
func backSoon(words []byte) bool {
	d := provider.BackIn(words)
	return d > 0 && d <= soonest
}

const restErrorRunes = 300

// restAfter sets a failed candidate aside for as long as its failure says.
func (s *Server) restAfter(c *candidate, status int, header http.Header, body []byte) Rest {
	return s.restAfterMarked(*c, status, header, readError(body), provider.SharedPoolLimit(body))
}

// Once the reply has started, a named upstream error changes the route
// and usage status, never the HTTP status already sent to the agent (#4855).
func (s *Server) finishStreamFailure(a *generationAttempt, rules retryRules, refusedKey func() string) {
	c, h, call, try := a.member, a.reply, a.call, a.try
	if h.looped != "" {
		try.Fail = failLoop
		return
	}
	refusal := h.xai
	if !refusal.refused() {
		refusal, call.Error = streamRefusal(c.p, call.Usage.ErrType, call.Error)
	}
	text := readError([]byte(call.Error))
	named := failedNamed(h.header, namedStatus(text.raw))
	if named >= 400 && !h.refusedAfter {
		call.Status, try.Status = named, named
	}
	try.Fail = text.failureOf(c, call.Status)
	if c.p.PassesErrors() || rules.passes(named) {
		return
	}
	switch {
	case c.p.TurnedAway(http.StatusForbidden, text.words):
		rest := s.restAfterMarked(*c, http.StatusForbidden, h.header, text, provider.SharedPoolLimit(text.raw))
		try.Fail, try.Rest = restFail(rest, http.StatusForbidden, text), &rest
	case refusal.refused():
		rest, rested, _ := noteXAIRefused(xaiConvKey(refusedKey()), c, http.StatusForbidden, refusal, time.Now())
		if rested {
			try.Rest = &rest
		}
		try.Fail = refusalFail(refusal.note())
	case h.refusedAfter:
		try.Fail = failRefused
	case named >= 400 && named < 500 && !text.retryable(named):
		return
	case lateRests(call.Error):
		rest := s.restAfterMarked(*c, call.Status, h.header, text, provider.SharedPoolLimit(text.raw))
		try.Fail, try.Rest = restFail(rest, call.Status, text), &rest
	}
}

// restAfterMarked keeps an upstream routing fact through gateway error
// translation without putting it in the response sent to the client.
func (s *Server) restAfterMarked(c candidate, status int, header http.Header, e errorText, sharedPool bool) Rest {
	body := e.body
	// an error carried under a 200 rests as its own status would, and
	// says that status where the rest is shown — first among equals the
	// one its stream's error frame named outright (#4855)
	status = failedNamed(header, e.carriedStatus(status))
	// the wait its body carries counts as one its headers said: the
	// ChatGPT backend's overload says it there (#9332)
	header = withCarriedWait(header, body)
	now := time.Now()
	d := fallbackCooldown
	why := e.failureOf(&c, status)
	var vendorQuota bool
	if c.retryDeclined && remoteSessionCap(c.p, status, body) {
		// Existing conversations can still use the key (#10166).
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if e.imageLimitRefused(status) {
		// The provider is fine for smaller or fewer images (#7870, #10284);
		// only this request exceeds its cap, so a group may try a sibling
		// without cooling it.
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if scopeRefused(status, body) {
		// the key lacks this endpoint's scope and serves the others: only
		// this request fails, and the key isn't set aside for it
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if why == failOther && azureSuspended(&c, status) {
		// an Azure key that answered before, refused 401: its
		// subscription disabled for its credit spent, back when Azure
		// enables it again (azure_suspended.go)
		why = failSuspended
	}
	if why == failCut {
		// a plugin ended the turn on purpose, its upstream's stream having
		// died mid-call (plugins#38): the account is as good as it was, the
		// request is asked again, and no rest and no failure counted (#2873)
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if c.off {
		// an account or key turned off, pinned (pinOff): routing leaves it
		// out as it is, and a rest would stand over it once it is on
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if c.p.PassesErrors() {
		// the user leaves its errors to the client (errors=pass): none of
		// its keys is set aside for one, and the next request is asked
		// as this one was
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if header.Get(zdrHeader) != "" || zdrRefused(status, body) {
		// Command Code's Zero Data Retention setting refused the request:
		// the model and the account are as good as they were, and answer
		// as soon as the switch is off
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if retentionRefused(status, e.words) {
		// the account's data retention mode at Bedrock refused the model:
		// nothing else is affected, and it answers once the mode is set
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if s.offlineFailure(&c, status, body) {
		// this computer had no network: the provider is as good as it
		// was, and is asked again once the network is back (offline.go)
		return Rest{Why: failOffline, Status: status, By: "off", Until: now}
	}
	if why == failUnreached {
		// a subscription account's request got no reply from its
		// vendor's host (unreached.go): every account of it goes the same
		// way and would have failed the same. Rested, each one asked in
		// turn sat out a minute and more for the network's doing (Conan
		// on Discord: six ChatGPT Team accounts "502 · failed" on EOF)
		return Rest{Why: failUnreached, Status: status, By: "off", Until: now}
	}
	if loopedBack(&c, status) {
		// a remote magpie the request came back to: the way is closed
		// for this request, not the remote (remote_loop.go)
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if provider.LocalFolderRefused(status, body) {
		// it works in a folder on the computer magpie runs on, and the
		// agent asking isn't connected there (local_folder.go), a Remote
		// magpie's word for one of its own included: it answers the next
		// agent that is
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if lanUnreached(&c, status, body) {
		// a Remote magpie on a network this computer isn't on now: it
		// is passed over while it can't be reached, and asked again the
		// moment it can (lan_reach.go)
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if regionRefused(status, e.words) {
		// the vendor refused where the request came from (regionWords):
		// the network's doing, and the edge's the connection reached, not
		// the account's. Every account asked on that connection was
		// refused the same, and all of them rested, while a new
		// connection answered seconds later (#5182). None is set aside
		// and the failure counts nowhere; the next try goes out on a new
		// connection (regionFresh)
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if legalRefused(status, e.words) {
		// a 451: the vendor won't serve this request's content, which the
		// same account serves the moment a word of it changes (Winnie7572
		// on X). Not the account's doing: none is set aside, wherever the
		// 451 is read (a System One group, a stream's late error frame)
		return Rest{Why: failRefused, Status: status, By: "off", Until: now}
	}
	if host := pluginHostFail(status, body); host != "" || why == failLocalCapacity || why == failRuntime {
		// magpie's own plugin host, out of slots (#10946) or without its
		// Bun (#11615): nothing reached the provider, so never rest or
		// count failures
		return Rest{Why: cmp.Or(host, why), Status: status, By: "off", Until: now}
	}
	if c.p.LocalToolFailure(e.words) {
		// A relay's bridge failure belongs to the remote machine.
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if status == http.StatusForbidden && provider.HarnessOnly(e.words) {
		// OpenRouter serving a free model only to the agent apps it lists
		// (provider.HarnessOnly): the app the request came from was
		// turned away, not the key, whose other models answer as before,
		// nor the model, which another agent's request may be served. Read
		// as the key's 403 it set every OpenRouter model aside
		// (Wade111999 on X); none is set aside and the failure counts
		// nowhere
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if status == http.StatusBadRequest && signatureRefused.Match(e.words) || historyRefused(status, e.words) {
		// Google turned a thought signature away as one it didn't give
		// (signatureRefused), or a relay a signed turn as not the one it
		// signed (historyRefused, #9566): the history's doing, not the
		// account's. A group that moved from Vertex AI to AI Studio was
		// refused on every account alike (mimi001234); none is set aside
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if c.p.ModelUnavailable(status, body) || c.p.ModelQueued(status, body) {
		return modelMoment(why, status, now)
	}
	if sessionIDRequired(status, body) {
		return modelMoment(why, status, now)
	}
	if status == http.StatusBadGateway && bodyHas(body, openCodeBare) {
		// OpenCode's bare 400 (openCodeBareRefusal, #3740) is about the
		// request, not the key: the key's other requests go through, so
		// none is set aside and the failure counts nowhere
		return Rest{Why: why, Status: status, By: "off", Until: now}
	}
	if status >= http.StatusBadRequest {
		// 400, 403 (Factory's content_policy_rejected), 422 (NVIDIA NIM's
		// content safety screening), 451, or a 502 wrapping Anthropic's
		// safeguards refusal (#10216): read from the vendor's error object
		if _, ok := policyRefusal(body); ok || e.xaiRefusal(c.p, status).content {
			// the safety filter refused the request's content (#3274:
			// Codex's 400 cyber_policy), read from the vendor's error
			// object, never from words a body may echo of the request:
			// any account is refused it alike, so none is set aside and
			// the failure counts nowhere. The serve loop doesn't rest a
			// refusal it reads (failRefused); this holds for every other
			// route that rests one
			return Rest{Why: failRefused, Status: status, By: "off", Until: now}
		}
	}
	// read before the allowance is asked again below: out of a pool that
	// counts some models only, the account's others are still in theirs
	// (Cursor's Auto with Other Models used up)
	pooled := why == failQuota && c.pooled(now)
	// and none to tell from: the account rests, narrowed once read (#2036)
	unread := why == failQuota && c.p.Account != nil && len(allowances(c.p.Account.UsageAgent())[c.p.Account.User]) == 0
	// or read before the model's own window filled: its pool is among them,
	// no window known full, and the refusal (Claude Code's "You've hit
	// your limit" names no window) may be that pool's. The reading asked
	// for below tells (Fable's week used up, the other weekly quota left:
	// kaitokiku on X)
	if !unread && why == failQuota && !pooled && c.p.Account != nil && c.model != "" && c.full(now).IsZero() {
		unread = allowances(c.p.Account.UsageAgent())[c.p.Account.User].Scoped(c.windowsModel())
	}
	// a model the key's plan doesn't serve rests alone, counted by itself
	// (#1235): the key's other models are still served. So does a ZCode
	// trial entry zcode.z.ai's firewall blocked (zcodeTrialBlocked): the
	// account's GLM Coding Plan goes to another host
	modelUnserved := why == failOther && e.missingModel(&c, status)
	unserved := modelUnserved || why == failOther && c.p.TrialBlocked(c.model, status, e.words)
	// the vendor too busy for the request: the model's moment, not the
	// account's fault (vendorOverloaded)
	overloaded := why == failOther && !unserved && c.model != "" && e.vendorOverloaded(status)
	// its provider rests only for a quota used up (rate_rest_off.go): a
	// 429 that names none is one when a window is at 100%, spent till then,
	// and otherwise a moment's, for which it doesn't rest
	onlySpent := c.p.RestsOnlySpent() && (why == failRate || why == failOther && status == http.StatusTooManyRequests && !unserved)
	var reset time.Duration
	if why == failQuota || why == failRate || onlySpent {
		reset = e.resetsAt(now)
	}
	var spent time.Time
	rateOff := false
	if onlySpent {
		if spent = c.spentTill(sharedPool, now); !spent.IsZero() {
			why, pooled = failQuota, c.spentPooled(now)
		} else {
			rateOff = max(retryAfter(header, now), resetsNoted(header, now), reset) <= farWait
		}
	}
	if spent.IsZero() {
		// nothing says whose limit it is: the model's, till another of
		// the key's is refused so too (unsaid_limit.go)
		c.limits = unsaidLimit(&c, why, status, header, e.words, now)
	}
	said := c.p.MaskError(provider.APIError(body, http.StatusText(status)))
	r := Rest{Why: why, Status: status, By: "cooldown", Error: clipRunes(strings.TrimSpace(said), restErrorRunes)}
	if hint := c.p.RefusalHint(status, e.words); hint != "" {
		// a key at Anthropic's own API out of its organization's
		// credit, or a ClinePass key Cline doesn't take: the key's row
		// says what that means, after the vendor's words
		// (provider.RefusalHint)
		r.Error += " — " + hint
	}
	// out of allowance or credit for as long as magpie guessed: the vendor
	// named no time, nor did the user (asksAt)
	guessed := false
	// a failure counted past the account's, for its model alone (below)
	modelBackoff := false
	// a failure rested by a full window that counts some models only
	// (below): that model is out, not the account
	windowModel := false
	if why == failProxy {
		// the account is as good as it was; the proxy is the user's to start
		return r
	}
	if c.p.LimitRestOff && (why == failQuota || why == failCredit || why == failRate || status == http.StatusTooManyRequests) {
		// the user set it never to rest for a limit (provider.LimitRestOff;
		// zoecats on Discord: a local aggregator says "quota exhausted"
		// for the moment it switches upstreams, and the next request goes
		// through): not set aside, sunk or counted, and asked as ever. A
		// key refused, a model not served or a plain failure rests it as
		// before
		r.By, r.Until = "off", now
		return r
	}
	if rateOff {
		// neither rested nor counted. It still sinks where the user has
		// the rate limited sent to the back, and its windows are read
		// again, for the one that filled since
		if why == failRate {
			c.sinkRated(header, e.words, sharedPool, now)
		}
		c.rereadRated(now)
		r.By, r.Until = "rate-off", now
		return r
	}
	if why == failCredit || why == failQuota {
		// the vendor's words, for holdsFor to give again
		r.said = said
	}
	if modelUnserved {
		// the vendor's words, for holdsFor to give again
		r.unserved = true
		r.said = provider.APIError(body, http.StatusText(status))
	}
	if codexOutRefusal(c.p, provider.Responses, status, body) {
		r.out = append([]byte(nil), body...)
		r.outHeader = http.Header{}
		for k, vs := range header {
			if strings.HasPrefix(strings.ToLower(k), "x-codex-") {
				r.outHeader[k] = slices.Clone(vs)
			}
		}
	}
	switch why {
	case failCredit:
		d, r.By, guessed = creditRest, "credit", true
		if a := c.p.Account; a != nil && a.UsageAgent() == "codex" {
			// a ChatGPT account out of the credits its plan gives: they
			// come again with the plan, and the account answers again
			// once its own window renews, whichever comes first. Until the
			// time the refusal names, else the window its reading has
			// full (read whatever the credits it said it held: they are
			// what ran out), else a while; a reading that finds the window
			// renewed lifts it (renewed)
			al, _ := c.allowance()
			if w := e.resetsAt(now); w > 0 {
				d, r.By = w, "resets"
			} else if w := resetsNoted(header, now); w > 0 {
				d, r.By = w, "resets"
			} else if t := al.Full(c.windowsModel(), provider.SpentShareOf(c.p.Routing), now); !t.IsZero() {
				d, r.By = t.Sub(now), "window"
			} else if w := retryAfter(header, now); w > chatgptCreditRest {
				d, r.By = w, "retry-after"
			} else {
				d = chatgptCreditRest
			}
			d, guessed = min(d, provider.MaxMonthlyReset), false
		} else if !remoteModelRest(&c, why, header) {
			// a key out of money, or a subscription's or plugin's account
			// out of its credit: longer each time it is refused so again
			// (creditLadder). Rested by the id the rest is kept under
			// below; another computer's magpie rests its model for it, as
			// before. An account's rest is asked again before it ends only
			// when a reading of its windows finds it renewed or roomier
			// (renewed, eased): a WorkBuddy account answering 429
			// insufficient_quota 「额度已用尽」 for its credit package
			// rested a flat half hour, was asked and refused again every
			// half hour for good, and on each request when the rest of
			// its group rested too (FarSignalX on X)
			id := c.restKey()
			if c.p.PaidBesideFree(c.model) || c.p.FreeBesidePaid(c.model) || modelLimitedBy(&c, why, header, e.words) || c.limits != scopeKey {
				id = c.restID()
			}
			d, r.By, r.Failures, guessed = creditBackoff(id, header, e, now)
		}
	case failQuota:
		// a plugin's account refused so again once that moment is over
		// (creditsRefusedAgain) rests as one with no credits, below
		again := c.creditsRefusedAgain(now)
		if c.onCredits() && !again {
			// a Codex account that holds credits refused as out of its
			// allowance: at the moment a window is used up ChatGPT may
			// turn a turn away before it spends the credits, and the next
			// goes through on them (Zhenzhen on Discord: a new session
			// answered at once). Benched until the window renews, days
			// off, it would leave its credits unspent; it is asked again
			// after a moment instead, and the reading asked for again
			// below tells whether it still holds them
			d, r.By = fallbackCooldown, "credits"
			if t := c.creditsStanding(now); !t.IsZero() {
				// a plugin's account asked while that moment stands (the
				// last one left) keeps its end: moved on by each
				// refusal, it would never be over (creditsRefusedAgain)
				d = t.Sub(now)
			}
			break
		}
		// out of quota is out until the quota comes back: when the refusal
		// says (Claude Code's time, ChatGPT's resets_at — noted by
		// keepRetry once the error is put in words), else when the window
		// it filled renews, else as long as the vendor's headers ask — and
		// only a header is held to the longest wait, as a rate limit's
		// would be (#147: a ChatGPT account out until 21:34 read as back
		// "in 59 minutes", the resets_at turned Retry-After and cut to an
		// hour, then was tried, refused and benched again)
		d, r.By = quotaRest, "quota"
		noted := resetsNoted(header, now)
		if !spent.IsZero() && spent.Sub(now) >= max(reset, noted) {
			// a rate limit's own reset, sooner than the window it is
			// out of, says nothing of the window
			d, r.By = spent.Sub(now), "window"
		} else if reset > 0 {
			d, r.By = reset, "resets"
		} else if w := c.p.ModelResetDelay(e.words); w > 0 {
			d, r.By = w, "resets"
		} else if noted > 0 {
			d, r.By = noted, "resets"
		} else if t := c.full(now); !t.IsZero() {
			d, r.By = t.Sub(now), "window"
		} else if t := c.creditsWindow(again, now); !t.IsZero() {
			d, r.By = t.Sub(now), "window"
		} else if w := retryAfter(header, now); w > 0 {
			d, r.By = w, "retry-after"
		}
		var period provider.QuotaRefusal
		period, vendorQuota = c.p.SpentQuota(status, e.words)
		if period.Window > 0 && (r.By == "quota" || r.By == "retry-after") {
			if w := retryAfterSaid(header, now); w > 0 {
				d, r.By = min(w, period.Window), "retry-after"
			}
		} else if period.Monthly && r.By == "quota" {
			d, r.Failures = monthlyBackoff(&c, now)
		}
		// a month's allowance whose refusal named its reset is out till
		// then, past the week's cap (#3276); nothing else is held longer
		guessed = r.By == "quota" && r.Failures == 0
		longest := longestQuota
		if r.By == "resets" && provider.MonthlyLimit(e.words) {
			longest = provider.MaxMonthlyReset
		}
		d = min(d, longest)
	case failRate:
		d, r.By, r.Failures = s.rateRest(&c, header, e.words, reset, sharedPool, now)
		// rate limited with quota left: to the back, where the order sinks
		c.sinkRated(header, e.words, sharedPool, now)
	case failRestricted:
		// out until the vendor lifts it: an appeal, not a wait (#1849).
		// Its words, for routeHold.reply to give again while it rests
		d, r.By = restrictedRest, "restricted"
		if by := c.p.Suspension(status, e.words); by != "" {
			// suspended or banned, its vendor says, and nothing of when it
			// won't be: out as one disabled is
			d, r.By, r.Vendor = disabledRest, "disabled", by
		} else if c.p.XAIDenied(status, e.words) {
			d, r.Failures = restDenied(&c, now)
			r.By, r.Vendor = byTurnedAway, "xAI"
		}
		r.said = said
		if c.p.PlanIneligible(e.carriedStatus(status), e.words) {
			// OpenAI won't let the ChatGPT account share its plan: out
			// until the user checks it again or removes it, its row and
			// the agent told what that means and what works instead
			d, r.By, r.Vendor = disabledRest, "ineligible", "OpenAI"
			if !strings.Contains(r.Error, provider.SIWCNotEligibleHint) {
				r.Error += " — " + provider.SIWCNotEligibleHint
			}
			r.said += " — " + provider.SIWCNotEligibleHint
		}
	case failSuspended:
		// until it answers again: asked in the background (probeable)
		d, r.By = suspendedRest, "suspended"
	case failVerify:
		d, r.By = verifyRest, "verify"
		// the error as the agent was given it, and the link in it
		r.said, r.hold = provider.APIError(body, ""), now.Add(verifyHold)
		if !json.Valid(body) {
			link, _ := provider.Verification(body)
			r.said = provider.VerifyMessage(string(body), link)
		}
		r.Link, _ = provider.Verification([]byte(r.said))
	default:
		if overloaded {
			// the vendor's servers too busy for anyone (celestial_eagle_99230
			// on Discord: ChatGPT's 529 server_is_overloaded on gpt-6-sol
			// rested eight Plus accounts each up to the 10-minute cap,
			// "failed 5 times in a row", and left nothing to answer). It
			// says nothing of the account: no failure is counted on its
			// ladder, and its model alone sits out on it, on a ladder of
			// its own (restOverload). Flat at 30s, an account that
			// answered 529 for days was asked again every half a minute,
			// and more as each of Codex's retries asked it (希莉綾 on
			// Discord: two ChatGPT Business accounts banned after days of
			// 529s)
			d, r.By, r.Failures = restOverload(&c, header, now)
			break
		}
		if modelUnserved && planLacks(&c, status, header, e, now) {
			// until the user buys a plan: not asked every ten minutes
			d, r.Failures = planRest(&c, c.restID(), now)
			r.By = byPlan
			break
		}
		counted := c.restKey()
		if unserved {
			counted = c.restID()
		}
		// failing again while it still rests for a failure of this kind —
		// asked all the same, as the last one left, or by the request's
		// own patience going over every account again — keeps the count
		// where it is, as a rate limit does (rateRest): it climbs once a
		// rest has ended and it fails again. Before, one request whose
		// model failed alike on every account (a 5xx, asked a dozen times
		// over by patience) counted each account a dozen times and rested
		// them all the 10-minute cap at once (ly on Discord: seven Codex
		// accounts on gpt-6-astra, all resting minutes)
		again := backingOff(counted, now) || !unserved && c.model != "" && backingOff(c.restID(), now)
		routed.Lock()
		if !again {
			routed.failures[counted]++
		}
		n := max(routed.failures[counted], 1)
		// the model's own count too, which only its own answer clears: on
		// an account serving several models, a sibling's answer clears
		// the account's count, and a model that keeps failing between
		// them rested a minute forever (#2241, weizsw). Counted past the
		// account's, a sibling answered since it last did, so the failure
		// is the model's: it climbs its own ladder and rests alone. A
		// candidate naming no model has no sibling to tell apart
		if !unserved && c.model != "" {
			if !again {
				routed.failures[c.restID()]++
			}
			if own := routed.failures[c.restID()]; own > n {
				n, modelBackoff = own, true
			}
		}
		routed.Unlock()
		capAt := longestRetry
		if c.p.Account == nil && why == failOther && !unserved && status == http.StatusUnauthorized {
			capAt = longestKeyAuth
		}
		d, r.By, r.Failures = min(fallbackCooldown<<min(n-1, 11), capAt), "backoff", n
		// a subscription that failed with a window full is out of it,
		// whatever it said; a key isn't: a relay out of accounts for
		// everyone (sub2api's 503) says nothing of the key's own windows.
		// Held to the longest an account out of quota sits out: the window
		// is the vendor's reading, and one read a year off (a /usage date
		// with no year) would bench the account until someone noticed.
		// Not a refusal (401, 403) that names no quota: one that did is
		// failQuota already, and a plain 403 is about the key or the
		// request, so a cached reading of 98% benched a working account
		// until its window reset (plugins#243, zygs1083-dotcom)
		if t := c.full(now); !t.IsZero() && c.p.Account != nil && !unserved && status != http.StatusUnauthorized && status != http.StatusForbidden {
			d, r.By, modelBackoff = min(t.Sub(now), longestQuota), "window", false
			// and when every full window that counts the model counts
			// some models only (Pooled), the model rests, not the
			// account: its other models are still in theirs
			// (plugins#817, zane668: ZCode's GLM-5.3 bucket spent, its
			// "exceed quota limit" read as a reply that did not stream,
			// rested the account a day, GLM-5.3-Flash's own bucket with
			// 71% left with it). A window of the whole account full
			// rests the account, as before
			windowModel = c.pooled(now)
		}
		if r.By == "backoff" && status >= http.StatusInternalServerError && c.reserve == 0 && c.p.AtOnce() > 0 {
			// one of the accounts a provider keeps at once (keepAtOnce)
			// failed with a 5xx that says nothing of it, as a gateway
			// page between the vendor and its servers does: once is
			// counted and not rested. A rest hands its seat to a reserve
			// for the whole rest, and every request, the conversations
			// on it, new ones and its subagents went to the reserve and
			// spent its allowance (NiroD721 on X: one 502 on a Codex
			// subagent's request, accounts at once 1). The request goes
			// on to the reserve all the same; the next one asks it
			// first, and a second failure in a row rests it from a
			// minute, as the ladder does
			if n == 1 {
				// Key, for unforbid to take the count back when an alike
				// failure on a mate says the request was at fault
				r.By, r.Until, r.Failures, r.Key = "once", now, n, c.restKey()
				return r
			}
			d = min(fallbackCooldown<<min(n-2, 10), longestRetry)
		}
	}
	// an account is kept by the agent its usage is asked of: a plugin's
	// by the plugin's provider ("plugin:grok"), not by "plugin"
	if a := c.p.Account; a != nil && why != failOther && why != failVerify && why != failRestricted {
		staleAllowance(a.UsageAgent(), a.User) // ask again what it has left
		if why == failQuota && a.UsageAgent() == "codex" {
			// the account Codex is signed in to may be out: the Codex app
			// greys its Send till it knows magpie is its provider
			codexMayBeUsedUp(a.User)
		}
	} else if a == nil && why != failOther && why != failVerify && why != failRestricted && why != failSuspended {
		staleKeyAllowance(c.p) // a key that reads its windows, too
	}
	if most := c.p.LimitRestMost(); most > 0 && d > most && (why == failQuota || why == failCredit || why == failRate || r.By == "window") {
		// the user set the most a limit rests it (provider.LimitRestCap,
		// #1421, LoneFireBlossom): a time the vendor named, a window read
		// full or magpie's own guess, each held to it. A key refused, a
		// model not served or a failure that keeps on is as before
		d = most
	}
	r.Until = onWall(now.Add(d))
	if a := c.p.Account; a != nil {
		r.agent, r.user = a.UsageAgent(), a.User
	} else if why == failQuota {
		// a key out of its own windows is back as soon as they are read
		// full no more, not only when they start again: its owner may
		// raise its limit, or reset its usage
		r.user = provider.KeyAllowanceID(c.p)
	}
	id := c.restKey()
	// OpenRouter identifies a provider's shared pool separately from its
	// account-wide free-tier limit. Only the former leaves sibling models ready.
	if why == failRate && c.isOpenRouterFree() && sharedPool {
		id = c.restID()
	}
	if pooled || unserved || modelBackoff || windowModel || overloaded ||
		why == failQuota && c.p.ModelQuotaSpent(c.model, status, body, e.words) ||
		why == failRestricted && c.p.ModelRestriction(c.model) ||
		modelLimitedBy(&c, why, header, e.words) {
		id = c.restID()
	}
	// out of credit, or of a quota, on a model that costs credits where
	// the subscription serves other models free is that model's: the free
	// ones draw on no credits, and the account still serves them (Creat.wu
	// on Discord: WorkBuddy AI's 14018 "Credits exhausted" on glm-5.3-flash
	// rested the account, and its free models went nowhere; Winnie7572 on
	// X and tkhs101's #7496: OpenCode Go's weekly limit on a paid model
	// rested the key, and its free models, which Go still served, were
	// answered the kept 429 in a millisecond). A free model the vendor
	// refuses all the same rests on its own refusal, which says nothing
	// of the paid ones (ggbdpq). Its rate limit is its own too (xzhih on
	// X): a 429 on hy4-flash-free held glm-5.3, which the key's windows
	// still had room for, for the rate limit's time
	if (why == failCredit || why == failQuota) && (c.p.PaidBesideFree(c.model) || c.p.FreeBesidePaid(c.model)) || freeRateAlone(&c, why) {
		id = c.restID()
	}
	if remoteModelRest(&c, why, header) {
		id, r.there = c.restID(), true
	}
	if c.limits != scopeKey && id == c.restKey() {
		id, r.unsaid = c.restID(), c.limits == scopeUnsaid
	}
	r.Key = id
	if id == c.restID() {
		r.Model = c.model
	}
	r.Rate = !vendorQuota && rateUntilSaid(why, r.By, e.words)
	r.Probed = probeable(&c, r, header, now) && !probeMissed(id, now)
	restingUntil.Lock()
	if why == failQuota || why == failCredit {
		// out for as long as magpie guessed: refused so the time before
		// too, it is held from now on, and asked again a minute on; a
		// refusal on its own is asked once more. A time the vendor named,
		// or the user set, holds it from the first
		if guessed {
			prev, had := restingUntil.note[id]
			r.first = !had || prev.Why != failQuota && prev.Why != failCredit
			r.askAt = now.Add(fallbackCooldown)
			if accountCredit(&c, r) {
				// an account out of its credit says so of the account,
				// not of a relay's moment: held till its rest ends
				// (holdsFor), or a reading has it asked (renewed, eased)
				r.first, r.askAt = false, r.Until
			}
		}
	}
	confirmedUnserved := false
	if modelUnserved {
		// refused as a model it doesn't serve: asked once more to confirm
		// (first; keeps a single bad relay channel from holding the model,
		// and lets a lone second try still ask), then held until the rest
		// ends (holdsFor), so a client retrying a dead model doesn't
		// hammer the vendor (AlanOpsLab, plugins#2780). Once the rest ends
		// and it fails again (prev.unserved still noted), it holds from
		// that refusal; Unrest or an answer clears the note.
		prev, had := restingUntil.note[id]
		r.first = !had || !prev.unserved
		confirmedUnserved = had && prev.unserved && prev.first
	}
	kept := keptRest(r) || keptRest(restingUntil.note[id])
	// a failure answering while a longer rest still stands doesn't shorten
	// it (#3289, wjq990112): a 429 resting for the minute it starts at used
	// to replace the half-hour rest a 402 out of credit had taken a moment
	// before, and the account was asked again as soon as it ended, refused,
	// and rested again, round after round. Whichever rest ends later
	// stands, as a slow start's does here, and a rest narrowed to a model
	// keeps the longer of the two. A time magpie only guessed (askAt set:
	// a quota or credit refusal that named none) gives way to the same
	// refusal's time the vendor names later, though it is sooner: the
	// vendor's word is what the guess stood in for
	prev := restingUntil.note[id]
	named := !prev.askAt.IsZero() && prev.Why == r.Why && (r.By == "resets" || r.By == "retry-after")
	if until, ok := restingUntil.m[id]; !ok || !until.After(r.Until) || named || confirmedUnserved {
		if confirmedUnserved && ok && until.After(r.Until) {
			r.Until = until
		}
		restingUntil.m[id] = r.Until
		restingUntil.note[id] = r
	}
	standing := restingUntil.m[id]
	restingUntil.Unlock()
	if a := c.p.Account; a != nil && a.UsageAgent() == "claude" && why == failQuota && id == c.restKey() {
		// a Claude account rested whole for its allowance is out for the
		// switch too, till the same time (claude-limits.json): it moved
		// Claude Code onto an account the gateway had set aside. A rest
		// of one model (Fable's own limit) leaves the account in
		provider.NoteClaudeOut(a.User, standing, r.said, r.By == "resets" || r.By == "window" || r.By == "retry-after")
	} else if a != nil && a.UsageAgent() == "claude" && why == failQuota && id == c.restID() {
		// and rested for its model's family alone (Anthropic's "You've
		// hit your Fable limit"), it is out for that family alone: the
		// switch still takes it as a spare for Claude Code on Opus
		provider.NoteClaudeModelOut(a.User, c.model, standing, r.said, r.By == "resets" || r.By == "window" || r.By == "retry-after")
	}
	if kept {
		saveRests() // a magpie started again rests it out, and climbs on
	}
	if r.Probed {
		s.probeLater(c.p, r, now)
	}
	// shown on its row till the limit is over, past its rest
	noteLimit(r, header, reset, now)
	if unread && id == c.restKey() && id != c.restID() {
		narrowing.Add(1)
		go narrowWhenRead(&c, r, awaitAllowance, allowances)
	}
	return r
}

// rateUntilSaid says a refusal read as out of quota until the time it
// names (by "resets") calls itself a rate or frequency limit (rateWords,
// words in a link apart): the app words its rest as rate limited, with
// that time. How long it rests, and what it rests, are a quota's.
func rateUntilSaid(why, by string, words []byte) bool {
	return why == failQuota && by == "resets" && rateWords.Match(provider.WithoutURLs(words))
}

// vendorOverloaded says a failure is the vendor's servers too busy for
// the request — a 529 (Anthropic's overloaded_error, the ChatGPT backend's
// server_is_overloaded), or a 5xx whose words say overloaded (Gemini's
// 503 "The model is overloaded") — which any account of it would have
// met alike (saidOverloaded).
func (e errorText) vendorOverloaded(status int) bool {
	if pluginHostFail(status, e.body) != "" {
		return false
	}
	w := e.words
	return saidOverloaded(status, string(w)) || demandRefused(status, w)
}

// demandRefused says a refusal, its words w (wordsOf), is the vendor too
// busy for anyone just now (demanded), under any status but a 401's
// sign-in or a 402's payment.
func demandRefused(status int, w []byte) bool {
	return status >= 400 && status != http.StatusUnauthorized && status != http.StatusPaymentRequired && demanded(w)
}

// demanded says an error's words (wordsOf) are the vendor too busy for
// anyone just now (demandWords), and say nothing of a balance or an
// allowance spent (brokeWords, spentSaidWords). Words in a link don't
// count, nor a CDN's guess at its origin (originGuess).
func demanded(w []byte) bool {
	w = provider.WithoutURLs(provider.ErrorExcerpt(w))
	if hasFoldASCII(w, "origin") {
		w = originGuess.ReplaceAll(w, nil)
	}
	return demandWords.Match(w) && !brokeWords.Match(w) && !spentSaidWords.Match(w)
}

// restFail is how a try's row words the failure its rest r was for: the
// vendor too busy for the request (vendorOverloaded) says so, as a told
// failure does (toldFail), where r's Why is failOther, rather than "403 ·
// failed".
func restFail(r Rest, status int, e errorText) string {
	if r.Why == failOther && e.vendorOverloaded(status) {
		return failOverloaded
	}
	return r.Why
}

// modelCooledDown is a relay's refusal of one model whose pooled
// credentials cooled down (modelCooling) or are spent (poolSpent): out of quota, credit or rate,
// the limit is that model's on the relay, and the key's other models are
// still asked (#3039). Its rest, its ladder and its sink are the model's,
// as a remote magpie's are (remoteModelRest).
func modelCooledDown(why string, words []byte) bool {
	if why != failQuota && why != failCredit && why != failRate {
		return false
	}
	return modelCooling.Match(words) || poolSpent.Match(words)
}

func modelLimitedBy(c *candidate, why string, header http.Header, words []byte) bool {
	return modelCooledDown(why, words) || (why == failQuota || why == failRate) && c.p.ModelLimit(c.model, header, words, why == failRate)
}

// remoteModelRest says a refusal for want of quota, credit or rate rests
// only the model it was about, when it came from another computer's magpie
// (a Remote magpie provider, LAN share): that magpie serves each of its
// models from its own providers and rests them itself, so one of them out
// of quota there says nothing of the others (bigsteven on Discord: the
// remote's 429 for one model rested every model on it for the 3 hours it
// named). A restricted account, or one its vendor wants verified first, is
// that computer's account too, on the model it serves there (#1849: the
// restricted one says so in magpie's own words, which no vendor uses, so
// the refusal is read whoever answered). Its key refused, or the computer
// unreachable, still rests it whole, and so does the key's own limit there
// (keyLimited's 429, with remoteKeyLimitHeader), which refuses every model
// alike (#2077). A magpie added by hand, as an OpenAI-compatible provider
// of its own name, is one all the same: its reply names the provider that
// answered there (providerHeader, which keepRetry notes as
// answeredThereHeader), as no vendor's does (lagrangepoint1813
// on Discord: "Remote Magpie: Claude Code: You've hit your session
// limit" answered every model of it for the five hours it named).
func remoteModelRest(c *candidate, why string, header http.Header) bool {
	if !c.p.IsRemoteMagpie() && header.Get(answeredThereHeader) == "" || header.Get(remoteKeyLimitHeader) != "" || header.Get(keyLimitThereHeader) != "" {
		return false
	}
	return why == failQuota || why == failCredit || why == failRate || why == failRestricted || why == failVerify
}

// restSlow counts a slow start — let go for no first token in its group's
// FirstToken — against the candidate's model on its account or key
// (restID), and rests that model there from the slowRests'th in a row: a
// minute, twice as long each time after, up to the provider's rest cap.
// One alone rests nothing, a long prompt being slow to start anywhere; a
// run ends when the model answers there (servedCandidate) or slowForget
// passes with none. Its other models and the account's other mates are
// asked as before (小八 on Discord: WorkBuddy's kimi-k3-1 and glm-5.3,
// out of a per-model token limit the vendor never named, stalled 15 times
// in 17 minutes, each request waiting 30s for it before the fallback
// answered). A slow start while it rests for one keeps the count where it
// is, so one request's tries don't stretch it.
func restSlow(c *candidate, now time.Time) (Rest, bool) {
	if c.off {
		return Rest{}, false
	}
	id := c.restID()
	prev, resting := restOf(id)
	routed.Lock()
	run := routed.slow[id]
	if now.Sub(run.at) >= slowForget {
		run.n = 0
	}
	if !resting || prev.Why != failSlow || run.n == 0 {
		run.n++
	}
	run.at = now
	routed.slow[id] = run
	routed.Unlock()
	if run.n < slowRests {
		return Rest{}, false
	}
	d, by := min(fallbackCooldown<<min(run.n-slowRests, 10), longestRetry), "cooldown"
	if run.n > slowRests {
		by = "backoff"
	}
	r := Rest{Why: failSlow, Status: http.StatusGatewayTimeout, Until: onWall(now.Add(d)), By: by, Failures: run.n, Key: id, Model: c.model}
	if a := c.p.Account; a != nil {
		r.agent, r.user = a.UsageAgent(), a.User
	}
	restingUntil.Lock()
	if until, ok := restingUntil.m[id]; ok && until.After(r.Until) {
		// resting longer already, for what another failure said
		kept := restingUntil.note[id]
		kept.Until = until
		restingUntil.Unlock()
		return kept, true
	}
	ladder := keptRest(restingUntil.note[id])
	restingUntil.m[id] = r.Until
	restingUntil.note[id] = r
	restingUntil.Unlock()
	if ladder {
		saveRests() // its ended ladder rest is a slow one's now
	}
	return r, true
}

// restOverload is how long c's model sits out on its account after its
// vendor said it is overloaded (vendorOverloaded), By "overloaded", and
// how many overloads in a row that makes: overloadRest() the first time,
// twice as long for each one after, up to 20 times that (10 minutes),
// each a fifth longer or shorter at random; never shorter than the vendor's
// Retry-After, or the one its body carries (withCarriedWait), up to
// overloadRestMost. Overloaded again while it still
// rests (asked all the same, as the last one left, or by another request
// that took it before the rest) keeps the count where it is, so one
// request's tries don't climb it; it climbs once a rest is over and the
// vendor is still overloaded. The run ends when the model answers there
// (servedCandidate), or overloadForget passes with no overload.
func restOverload(c *candidate, header http.Header, now time.Time) (time.Duration, string, int) {
	id := c.restID()
	prev, resting := restOf(id)
	routed.Lock()
	run := routed.overloads[id]
	overloadStep(&run, resting && prev.By == "overloaded", now)
	routed.overloads[id] = run
	routed.Unlock()
	return overloadRestFor(run, header, now), "overloaded", run.n
}

// overloadStep moves run, a model's overloads in a row on one account,
// on by an overload at now: a new spell after overloadForget, the same
// step while it still rests for one (resting), one step up otherwise.
func overloadStep(run *slowRun, resting bool, now time.Time) {
	if now.Sub(run.at) >= overloadForget {
		run.n = 0
	}
	if !resting || run.n == 0 {
		run.n++
	}
	run.at = now
}

// overloadRestFor is how long run's step rests the model (restOverload).
func overloadRestFor(run slowRun, header http.Header, now time.Time) time.Duration {
	d := min(overloadRest()<<min(run.n-1, 10), 20*overloadRest())
	d = time.Duration(float64(d) * overloadJitter())
	if w := retryAfter(header, now); w > d {
		d = min(w, overloadRestMost)
	}
	return d
}

// overloadRest is the first rest of a model its vendor said is
// overloaded: 30 times retryPause, 30s, as the patience's longest pause
// (replanLongest).
func overloadRest() time.Duration { return 30 * retryPause }

// overloadJitter spreads an overload rest ±20%, so a pool's accounts
// don't come back together (a variable for tests to set the order they
// come back in, TestGroupAsksAMemberBackAfterTheRound)
var overloadJitter = func() float64 { return 0.8 + 0.4*rand.Float64() }

// forgetOverload lifts c's overload rest and starts its ladder over:
// what was overloaded is no longer where c is asked (a Remote magpie
// saved at another address while a request to it waited, le13ure on X).
func forgetOverload(c *candidate) {
	for _, key := range []string{c.restKey(), c.restID()} {
		if r, ok := restOf(key); ok && overloadRested(r) {
			clearRest(key)
		}
	}
	routed.Lock()
	delete(routed.overloads, c.restID())
	routed.Unlock()
}

// overloadRested says r is a rest its vendor's overload took
// (restOverload).
func overloadRested(r Rest) bool {
	return r.By == "overloaded"
}

// unservedRested says r is a rest after its vendor said it doesn't serve
// the model on this key or account (modelRefused, codeAssistModelMissing).
func unservedRested(r Rest) bool {
	return r.unserved && r.said != ""
}

// backingOff says key still rests after a failure that said nothing of
// why (failOther), whose count a failure now would climb.
func backingOff(key string, now time.Time) bool {
	restingUntil.Lock()
	defer restingUntil.Unlock()
	until, ok := restingUntil.m[key]
	return ok && now.Before(until) && restingUntil.note[key].Why == failOther
}

// freeRateAlone says whether a rate limit is the model's alone because
// it is a free model beside paid ones (OpenCode Go's hy4-flash-free beside
// glm-5.3, xzhih on X): its rest, its backoff count and its sink are kept
// to the model, so the paid models the key still has room for go on.
func freeRateAlone(c *candidate, why string) bool {
	return why == failRate && c.p.FreeBesidePaid(c.model)
}

// vendorSaidWhen says whether a 429's headers or body name a time it is
// limited till, as rateRest reads them.
func (e errorText) vendorSaidWhen(header http.Header, now time.Time) bool {
	return max(retryAfter(header, now), resetsNoted(header, now), e.resetsAt(now)) > 0
}

// rateRest is how long a rate-limited candidate sits out: as long as the
// vendor says (Retry-After, a reset header or a reset time in its error),
// and a minute when it says nothing. One limited again as soon as its rest
// is over sits out twice as long as the last time, up to longestRateRest,
// until it answers: a free model WorkBuddy keeps refusing with 429 while
// the account still has credits was asked every minute, a request lost
// each time before the next model of the group was (01huadalang). Failing
// again while still resting — tried anyway, the last one left — keeps the
// count where it is, so one request's own retries don't stretch it.
func (s *Server) rateRest(c *candidate, header http.Header, words []byte, reset time.Duration, sharedPool bool, now time.Time) (time.Duration, string, int) {
	id := c.restKey()
	if c.isOpenRouterFree() && sharedPool || remoteModelRest(c, failRate, header) || modelLimitedBy(c, failRate, header, words) || freeRateAlone(c, failRate) || c.limits != scopeKey {
		id = c.restID()
	}
	n := 1
	restingUntil.Lock()
	if prev, ok := restingUntil.note[id]; ok && prev.Why == failRate {
		until := restingUntil.m[id]
		switch {
		case now.Before(until):
			n = max(prev.Failures, 1)
		case now.Sub(until) < rateForget:
			n = max(prev.Failures, 1) + 1
		}
	}
	restingUntil.Unlock()
	d, by := min(fallbackCooldown<<min(n-1, 10), longestRateRest), "cooldown"
	if n > 1 {
		by = "backoff"
	}
	// a Retry-After is held to the longest wait, as any vendor's "try
	// again in" is; a time the refusal names for when the account is back
	// (resetsAt, or as keepRetry noted it) is a statement of when it is,
	// believed as far as out of quota believes it: the same words rested
	// 8 days read as out of quota and an hour read as a rate limit (#1669)
	said, saidBy := retryAfter(header, now), "retry-after"
	if w := resetsNoted(header, now); w > said {
		said, saidBy = min(w, longestQuota), "resets"
	}
	if reset > said {
		said, saidBy = min(reset, longestQuota), "resets"
	}
	if said > 0 && said >= d {
		d, by = said, saidBy
	}
	return d, by, n
}

// full is when a subscription — or a key that reads its own windows —
// whose allowance, as last known, has a window used up for the
// candidate's model renews; zero otherwise. Used up is all but
// (usedShare), except In order: there an account at 98% is still tried in
// its turn, and one that fails then isn't benched until its week renews
// unless the vendor said it was out (#530). A Codex account that goes on
// on its credits is never: a window used up doesn't stop it (onCredits);
// nor is a key whose vendor goes on past its windows on a balance it
// holds (Kimi Code's booster, #5721).
func (c *candidate) full(now time.Time) time.Time {
	return c.fullAt(provider.SpentShareOf(c.p.Routing), now)
}

// fullAt is full with a window used up at share.
func (c *candidate) fullAt(share float64, now time.Time) time.Time {
	a, _ := c.allowance()
	if spendsCredits(&c.p, a) || c.p.Account == nil && a.OnCredits() {
		return time.Time{}
	}
	full := a.Full(c.windowsModel(), share, now)
	// a Claude account Claude Code said is out for the model's family
	// alone ("You've hit your Fable limit", claude-limits.json: from the
	// warm-up, a /usage run or a refusal it wrote) is full for that
	// family's models till the reset it named, and not for the others
	if acct := c.p.Account; acct != nil && acct.UsageAgent() == "claude" {
		if t := provider.ClaudeModelOutUntil(acct.User, c.model, now); t.After(full) {
			full = t
		}
	}
	return full
}

// usedUp: by its last reading a window of c's for the model is used up
// (full), and nothing says it goes on past it. A Codex account the user
// lets spend its credits may go on on them though its reading says none:
// ChatGPT may say it holds them on the refusal alone (@123xtv03k on X,
// TestCodexCreditsHeardOnTheRefusal), so it is asked in its place and
// rests if refused. One that is used up goes behind every one with room
// (behindOthers, spentBehind).
func (c *candidate) usedUp(now time.Time) bool {
	if acct := c.p.Account; acct != nil && acct.UsageAgent() == "codex" && provider.CodexCredits(acct.User) {
		return false
	}
	return !c.full(now).IsZero()
}

// onCredits: c is a Codex account that goes on past its allowance on its
// credits, as its last reading says, and the user lets it spend them
// (provider.CodexCredits): its allowance used up, the vendor spends the
// credits, so it isn't benched until the window renews (豆子 on Discord).
func (c *candidate) onCredits() bool {
	a, _ := c.allowance()
	return spendsCredits(&c.p, a)
}

// creditsAgain says whether c, refused with status and body, is asked
// again at once: a Codex account on its credits (onCredits) that the
// vendor said is out of its allowance. At the moment a window is used
// up ChatGPT may refuse the turn before it goes on to the credits; the
// next request is answered on them. A plugin's account held past that
// moment (creditsHeld) is not.
func (e errorText) creditsAgain(c *candidate, status int) bool {
	return status == http.StatusTooManyRequests && e.failure(status) == failQuota && c.onCredits() && !c.creditsHeld(time.Now())
}

// creditsRefusedAgain: c is a plugin's account on its credits (onCredits)
// refused out of quota once more after the moment's rest the last such
// refusal took ("credits") is over, with no answer between (clearRest
// drops that rest's note). ChatGPT answers the next turn on the credits;
// a plugin's vendor may keep refusing till the window renews, with
// credits held: the user turned its auto-deduct off, or the credits
// don't pay for the model (#9534). Asked every minute, it was refused
// every minute till then. Read under the rest's id, the model's for a
// refusal that names it, as for the account's.
func (c *candidate) creditsRefusedAgain(now time.Time) bool {
	if c.p.Account == nil || !strings.HasPrefix(c.p.Account.UsageAgent(), "plugin:") || !c.onCredits() {
		return false
	}
	restingUntil.Lock()
	defer restingUntil.Unlock()
	for _, id := range []string{c.restKey(), c.restID()} {
		r, ok := restingUntil.note[id]
		until, had := restingUntil.m[id]
		if ok && had && r.Why == failQuota && r.By == "credits" && !now.Before(until) {
			return true
		}
	}
	return false
}

// creditsStanding is when the moment's rest ("credits") of c, a plugin's
// account, ends while it still stands; zero otherwise.
func (c *candidate) creditsStanding(now time.Time) time.Time {
	if c.p.Account == nil || !strings.HasPrefix(c.p.Account.UsageAgent(), "plugin:") {
		return time.Time{}
	}
	restingUntil.Lock()
	defer restingUntil.Unlock()
	for _, id := range []string{c.restKey(), c.restID()} {
		r, ok := restingUntil.note[id]
		if until, had := restingUntil.m[id]; ok && had && r.Why == failQuota && r.By == "credits" && now.Before(until) {
			return until
		}
	}
	return time.Time{}
}

// creditsWindow is, for a plugin's account refused on its credits again
// (creditsRefusedAgain, again), when the window its last reading has
// used up for the model renews, read as for an account with no credits:
// full is zero for one on them. Zero otherwise.
func (c *candidate) creditsWindow(again bool, now time.Time) time.Time {
	if !again {
		return time.Time{}
	}
	a, _ := c.allowance()
	return a.Full(c.windowsModel(), provider.SpentShareOf(c.p.Routing), now)
}

// creditsHeld: c is a plugin's account on its credits resting out of
// quota for longer than a moment (creditsRefusedAgain's rest): asked all
// the same, as the last one left, its refusal is not asked again at once
// (creditsAgain), as the vendor refuses it till then.
func (c *candidate) creditsHeld(now time.Time) bool {
	if c.p.Account == nil || !strings.HasPrefix(c.p.Account.UsageAgent(), "plugin:") {
		return false
	}
	for _, id := range []string{c.restKey(), c.restID()} {
		if r, ok := restOf(id); ok && r.Why == failQuota && r.By != "credits" && now.Before(r.Until) {
			return true
		}
	}
	return false
}

// spendsCredits is onCredits for the account of p, whose allowance is a:
// a Codex account the user lets spend them, or a plugin's account whose
// plugin says it goes on past a window on credits it holds
// (plugin.UsageWindow.Credits).
func spendsCredits(p *provider.Provider, a provider.Allowance) bool {
	if p.Account == nil || !a.OnCredits() {
		return false
	}
	ag := p.Account.UsageAgent()
	return ag == "codex" && provider.CodexCredits(p.Account.User) || strings.HasPrefix(ag, "plugin:")
}

// creditsLast: c is a Codex account on its credits (onCredits) that the
// user set to spend them only after everything else
// (provider.CodexCreditsLast), and by its last reading a window for the
// model is used up, where an account set not to spend them is held: it
// goes on on its credits now, so it is tried after every candidate that
// isn't (restLast), in its place among those that are. A call ChatGPT
// counts in no window (freeOnChatGPT) spends no credits, so it stays.
// Asked for gokoshiki on Discord: a subscription, then an API key, then
// the subscription's credits.
func (c *candidate) creditsLast(now time.Time) bool {
	acct := c.p.Account
	if acct == nil || acct.UsageAgent() != "codex" || !provider.CodexCreditsLast(acct.User) || provider.ChatGPTReviewFree(c.model, acct.Plan) {
		return false
	}
	return c.pastWindows(now)
}

// pastWindows: by its last reading a window of c's for the model is used
// up, where an account not let spend credits is held, and c goes on past
// it on its credits (spendsCredits).
func (c *candidate) pastWindows(now time.Time) bool {
	a, _ := c.allowance()
	return spendsCredits(&c.p, a) && a.CapHeld(c.windowsModel(), provider.WindowCaps{Credits: true}, now) != nil
}

// creditsBehind: c is a plugin's account gone on past its windows on
// credits it holds (pastWindows), which its vendor spends after them and
// which last longer: a Kiro trial's run a year, the plan's credits end at
// the month's reset. Its provider's accounts not so are asked before it
// (weigh), so no plan's credits are lost unspent while a trial's are spent.
func (c *candidate) creditsBehind(now time.Time) bool {
	return c.p.Account != nil && strings.HasPrefix(c.p.Account.UsageAgent(), "plugin:") && c.pastWindows(now)
}

// behindOthers is cs with those on credits that go behind (creditsBehind)
// after the others with room, and before those used up with nothing to go
// on with (usedUp), each in its order, and the rest keys of those on
// credits. One used up goes behind whatever the routing, with or without
// one on credits: any window of it read used up, the week as much as the
// five hours. Before, only Quota first's own tiers (and Until used up's)
// put it there, and In order, In turn, by weight, Free first and Speed
// first sent it requests in its turn while another had room
// (gaubeebangeel on X: an Open Design account's 7 days used up, its 5
// hours not, was still sent requests, which Open Design answers on the
// wallet). It is never dropped: when it is the only one, or every one is
// used up, it is still asked, its refusal resting it as before.
func behindOthers(cs []candidate, now time.Time) ([]candidate, map[string]bool) {
	first := 0
	for first < len(cs) && !cs[first].creditsBehind(now) && !cs[first].usedUp(now) {
		first++
	}
	if first == len(cs) {
		return cs, nil // as nearly every request finds them: nothing copied
	}
	ahead := append(make([]candidate, 0, len(cs)), cs[:first]...)
	var behind, spent []candidate
	var keys map[string]bool
	for i := first; i < len(cs); i++ {
		c := &cs[i]
		switch {
		case c.creditsBehind(now):
			behind = append(behind, cs[i:i+1]...)
			if keys == nil {
				keys = map[string]bool{}
			}
			keys[c.rest] = true
		case c.usedUp(now):
			spent = append(spent, cs[i:i+1]...)
		default:
			ahead = append(ahead, cs[i:i+1]...)
		}
	}
	if len(behind) == 0 && (len(spent) == 0 || len(ahead) == 0) {
		return cs, nil
	}
	return append(append(ahead, behind...), spent...), keys
}

// allowance is the candidate's allowance as last known: a subscription
// account's, or a key's own windows when magpie reads them (a sub2api
// key's limits, provider.KeyAllowance). ok is false when it isn't known.
func (c *candidate) allowance() (provider.Allowance, bool) {
	if a := c.p.Account; a != nil {
		al, ok := allowances(a.UsageAgent())[a.User]
		return al, ok
	}
	return keyAllowance(c.p)
}

// windowsModel is the id c's allowance counts: an account's windows
// name the vendor's own model, even when the user lists it by another
// id; a key's quota groups name the listed model (#8661)
func (c *candidate) windowsModel() string {
	if c.p.Account == nil {
		return c.model
	}
	return c.p.OwnModelID(c.model)
}

// keepRetry passes on, with a vendor's error, what it said about when to
// try again: restAfter reads it to rest the candidate that long, and an
// agent given the error reads it too. When it said so in the error itself
// (ChatGPT's resets_at), that goes on as Retry-After.
func (e errorText) keepRetry(dst, src http.Header) {
	for k, vs := range src {
		l := strings.ToLower(k)
		// retry-after-ms too, which OpenCode's gateway can send and
		// OpenCode reads first (retryAfterSaid)
		if l == "retry-after" || l == "retry-after-ms" || strings.Contains(l, "ratelimit") && strings.Contains(l, "reset") {
			dst[k] = vs
		}
	}
	now := time.Now()
	if d := e.resetsAt(now); d > 0 {
		// the error the agent gets says it in words, not resets_at: the
		// time goes on beside it, for restAfter to rest it that long
		dst.Set(resetsHeader, strconv.FormatInt(now.Add(d).Unix(), 10))
		if dst.Get("Retry-After") == "" {
			// a part of a second counts as one: a client that waits what it
			// is told isn't back before the vendor's time
			dst.Set("Retry-After", strconv.Itoa(int((d+time.Second-1)/time.Second)))
		}
	}
	if src.Get(remoteKeyLimitHeader) != "" {
		// another magpie's gateway key is over its own limit: noted for
		// restAfter, which rests that magpie whole (remoteModelRest), as
		// the held try's header is all it reads (#2791, ggbdpq: the
		// marker was left out, and the key's limit rested one model). A
		// note, not the marker, so a magpie this one answers doesn't read
		// another's key limit as this one's
		dst.Set(keyLimitThereHeader, "1")
	}
	if who := src.Get(providerHeader); who != "" {
		// another magpie refused it, naming its provider that did: this
		// magpie's own name for the provider goes in the same header
		// (noteMember), so it is noted beside it, for restAfter
		dst.Set(answeredThereHeader, who)
	}
	if note, ok := policyRefusal(e.body); ok {
		// the error the agent gets keeps the vendor's words but not its
		// code (bio_policy): that it was the safety filter goes on beside
		// it, for settle to try the next account (#248)
		dst.Set(refusedHeader, note)
	}
	if zdrCoded.Match(e.body) {
		// the error the agent gets may lose Command Code's code: that it
		// was its Zero Data Retention setting goes on beside it
		dst.Set(zdrHeader, "1")
	}
	if src.Get(shapeToldHeader) != "" {
		// a plugin said another member may take the request
		// (notePluginShape): noted for the routing loop
		dst.Set(shapeToldHeader, "1")
	}
}

// keepRetryOut is keepRetry onto a reply that goes to the client as it
// is, with no holdWriter to drop magpie's own notes.
func keepRetryOut(dst, src http.Header, body []byte) {
	readError(body).keepRetry(dst, src)
	dst.Del(answeredThereHeader)
	dst.Del(shapeToldHeader)
	dst.Del(keyLimitThereHeader)
}

// keyLimitThereHeader carries, from keepRetry to restAfter, that another
// magpie refused with its gateway key's own limit (remoteKeyLimitHeader).
const keyLimitThereHeader = "X-Magpie-Key-Limit-There"

// A remote gateway key refuses a new conversation before routing.
// Match keySessionsSaid, distinct from a provider's own session limit.
func remoteSessionCap(p provider.Provider, status int, body []byte) bool {
	return status == http.StatusTooManyRequests && p.IsRemoteMagpie() &&
		bytes.Contains(body, []byte("its limit of conversations at once (Sessions at once)"))
}

// routedThere says a failure was another magpie's (a Remote magpie's)
// answer after its own routing had its turn: its same-one retries, its
// patience and its group's other members, which it was asked in full
// (answeredThereHeader). Asked again from here, every one of them ran
// again: one agent request sent the vendor 35 asks over 174s where the
// remote alone would have made 7 over 33s (YeYaka88 on X). It isn't asked
// again by this magpie's same-one retries or patience; this magpie's own
// other members still are, and a remote that couldn't be reached, or
// refused before routing, can still be tried unless it declined a retry.
func routedThere(header http.Header) bool {
	return header.Get(answeredThereHeader) != ""
}

// askedInFull says a failure came of a try that asked all it could: another
// magpie's after its own routing (routedThere), or a Claude account's after
// both the interactive mode and claude -p, in the stream its client waits
// on (askedTwiceHeader). Neither is asked again; other members still are.
func askedInFull(header http.Header) bool {
	return routedThere(header) || header.Get(askedTwiceHeader) != ""
}

// askedTwiceHeader carries, from the Claude bridge to the routing loop,
// that a turn's message the interactive mode didn't take was told to claude
// -p in the same stream already (relayFailing): its failure there, a 502
// that passes by its words, had the account asked again all the same.
const askedTwiceHeader = "X-Magpie-Asked-Twice"

// answeredThereHeader carries, from keepRetry to restAfter, the provider
// another magpie named on its refusal (providerHeader): the refusal is
// that magpie's model's (remoteModelRest).
const answeredThereHeader = "X-Magpie-Answered-There"

// refusedHeader carries, from keepRetry to settle, that an error status
// was the safety filter refusing the request, and what it said.
const refusedHeader = "X-Magpie-Refused"

// resetsHeader carries, from keepRetry to restAfter, when a subscription
// out of quota said it's back. A held error that is passed on after all
// leaves it out; one written straight to the agent carries it, harmlessly.
const resetsHeader = "X-Magpie-Resets-At"

// namedStatusHeader carries, from a relayed stream's error frame to the
// routing loop and restAfter, the status the frame named for itself
// (#4855): a plugin that already sent its 200 can only say what went
// wrong in the frame, and the status it names there — not the one its
// message's words guess — is what the failure rests as. The client never
// sees it.
const namedStatusHeader = "X-Magpie-Named-Status"

// failedNamed is status, or the status a relayed stream's error frame named
// for itself (#4855, namedStatusHeader), which the failure reads as.
func failedNamed(h http.Header, status int) int {
	if n, err := strconv.Atoi(h.Get(namedStatusHeader)); err == nil && n >= 400 && n < 600 {
		return n
	}
	return status
}

// resetsNoted is how long until the time keepRetry noted, if it did.
func resetsNoted(h http.Header, now time.Time) time.Duration {
	n, err := strconv.ParseInt(h.Get(resetsHeader), 10, 64)
	if err != nil || !time.Unix(n, 0).After(now) {
		return 0
	}
	return time.Unix(n, 0).Sub(now)
}

// carriedWaitHeaders are the headers a failure's body may carry its wait
// in (withCarriedWait).
var carriedWaitHeaders = []string{"Retry-After-Ms", "Retry-After"}

// withCarriedWait is header with the wait a failure's body carries in a
// headers object of its own, when the reply's headers say none: the
// ChatGPT backend's server_is_overloaded says how long to stay away
// there, {"error":{"code":"server_is_overloaded",…,"headers":
// {"retry-after":"371","retry-after-ms":"371000"}}}, over HTTP, in a
// stream's response.failed (whose failure body is that error object,
// eventOf) and beside an error event's error. Codex waits it out before
// it asks again (codex-rs sse/responses_error.rs, retry_after_header),
// and a WebSocket's error frame had its headers read so already
// (codexSocketError). Unread, an overloaded seat rested 30s, 60s, 120s
// and was asked again in each of its 5 or 6 minutes, and answered 529
// every time (DongMou85990 on X, #9332). header itself when the body
// carries nothing, or the reply said a wait of its own.
func withCarriedWait(header http.Header, body []byte) http.Header {
	for _, k := range carriedWaitHeaders {
		if header.Get(k) != "" {
			return header
		}
	}
	b := bytes.TrimSpace(body)
	if len(b) == 0 || b[0] != '{' || !bytes.Contains(b, []byte(`"headers"`)) {
		return header
	}
	// the first value alone: a stream's failure says its message after
	// the error object (eventOf)
	var first json.RawMessage
	if json.NewDecoder(bytes.NewReader(b)).Decode(&first) != nil {
		return header
	}
	var out http.Header
	for _, path := range []string{"error.headers", "response.error.headers", "headers"} {
		gjson.GetBytes(first, path).ForEach(func(k, v gjson.Result) bool {
			for _, name := range carriedWaitHeaders {
				if strings.EqualFold(k.String(), name) && (v.Type == gjson.String || v.Type == gjson.Number) {
					if out == nil {
						out = header.Clone()
						if out == nil {
							out = http.Header{}
						}
					}
					if out.Get(name) == "" {
						out.Set(name, v.String())
					}
				}
			}
			return true
		})
	}
	if out == nil {
		return header
	}
	return out
}

// retryAfter is when a vendor says to try again: Retry-After, in seconds
// or as a date, or the reset headers of OpenAI's and Anthropic's kind.
func retryAfter(h http.Header, now time.Time) time.Duration {
	return min(retryAfterSaid(h, now), longestWait)
}

// retryAfterSaid is retryAfter as the vendor said it, not held to the
// longest wait: the time a limit's notice is shown till (limitEnd).
func retryAfterSaid(h http.Header, now time.Time) time.Duration {
	var d time.Duration
	// retry-after-ms first, as OpenCode's client reads its gateway's
	// refusals (packages/ai/src/route/executor.ts, retryAfterMs, v2.4.4)
	// and OpenAI's and Anthropic's SDKs read theirs: a free model Zen
	// refused for 90 seconds rested 15 minutes (CorrectRoad on X)
	if v := h.Get("Retry-After-Ms"); v != "" {
		if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 && !math.IsInf(n, 0) {
			d = time.Duration(min(n, float64(math.MaxInt64/int64(time.Millisecond))) * float64(time.Millisecond))
		}
	}
	if v := h.Get("Retry-After"); v != "" && d <= 0 {
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			d = time.Duration(n * float64(time.Second))
		} else if t, err := http.ParseTime(v); err == nil {
			d = t.Sub(now)
		}
	}
	for k, vs := range h {
		k = strings.ToLower(k)
		if d > 0 || len(vs) == 0 || !strings.Contains(k, "reset") || !strings.Contains(k, "ratelimit") {
			continue
		}
		if base, ok := strings.CutSuffix(k, "-reset"); ok && strings.Contains(base, "ratelimit-unified") && h.Get(base+"-status") != "rejected" {
			// an allowance window that didn't refuse (allowed,
			// allowed_warning, or no status said) only says when it
			// renews, not when to try again: magpie says a Claude
			// account's kept 5-hour window on every reply of its own
			// (limitHeaders), and a passing 502 beside it was taken to
			// say "hours", so it was never asked again after a moment
			// (#8824). A window Anthropic rejected says when it is back
			continue
		}
		v := vs[0]
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			d = max(d, t.Sub(now))
		} else if w, err := time.ParseDuration(v); err == nil {
			d = max(d, w)
		} else if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 1e9 {
			d = max(d, time.Unix(n, 0).Sub(now))
		}
	}
	if d <= 0 {
		return 0
	}
	return d
}

var allowances = provider.Allowances

// Shares of an allowance past which an account is kept for when the others
// can't take a request (routes.LowShare, routes.UsedShare).
const (
	lowShare  = routes.LowShare
	usedShare = routes.UsedShare
)

// route orders one provider's candidates as its routing says.
func route(p provider.Provider, cs []candidate, model string, from provider.Protocol) []candidate {
	cs, _ = weighAs(&p, cs, model, from, false)
	return cs
}

// weighing is what one provider's candidates were ordered by: the share of
// its allowance each account has used and when that renews, and the tokens
// each served lately. The routing trace shows the same.
type weighing struct {
	lefts map[allowanceKey]left // the allowance of each account and model

	tokens map[string]float64 // least used: tokens each served lately
	calls  map[string]float64 // least used, of a media request: those each answered lately (servedMedia)

	// free is each seat's model costing nothing there, by rest key: filled
	// only when the routing weighs by it (routes.Strategy.ByFree)
	free map[string]bool

	// expires is when each free seat's quota is first lost (routes.Expires),
	// by rest key: filled only when the routing weighs by plan
	// (routes.Strategy.ByPlan, Free quota by expiry), a paid seat's too
	// when it weighs by price as well (Free, then cheapest)
	expires map[string]time.Time

	// price is what each seat's model costs at the request's time, by
	// restID (a group's heads can be two models on one key): filled only
	// when the routing weighs by it (routes.Strategy.ByPrice)
	price map[string]seatPrice

	// behind is the accounts on credits weigh put after the others
	// (creditsBehind), by rest key
	behind map[string]bool
	// window is each seat's model's context window, by restID: filled
	// only when the routing weighs by it (routes.Strategy.ByWindow)
	window map[string]int
}

// seatPrice is a seat's price at the request's time, as Cheapest weighed
// it and the trace tells it: a million tokens in and a million out, and
// whether that is its vendor's peak-hour price.
// priceClock is the hour Cheapest prices at; a test holds it.
var priceClock = time.Now

type seatPrice struct {
	in, out, cache float64
	peak           bool
	// a media request's (provider.UnitPrice): by is what each is the price
	// of when that isn't tokens of text, free when its model is said to
	// cost nothing there
	by   string
	each float64
	free bool
}

// tell is pr as the trace tells it.
func (pr seatPrice) tell() *SeatPrice {
	sp := &SeatPrice{Input: pr.in, Output: pr.out, CacheRead: pr.cache, Peak: pr.peak, Free: pr.free, Each: pr.each}
	if pr.by != "" {
		_, sp.Unit, _ = strings.Cut(pr.by, ":")
		switch {
		case sp.Unit == catalog.UnitToken:
			sp.Unit = "token"
		case sp.Unit == catalog.UnitSecond && strings.HasPrefix(pr.by, "audio."):
			sp.Unit, sp.Each = "minute", pr.each*60 // as its vendors price it
		}
	}
	return sp
}

func seatPriceOf(c *candidate, set *settings.Settings, at time.Time) (seatPrice, bool) {
	if c.media {
		u, ok := c.p.UnitPriceAt(set, c.model, at)
		return seatPrice{in: u.In, out: u.Out, by: u.By, each: u.Price, free: u.Free}, ok
	}
	pr, ok := c.p.PriceAt(set, c.model, at)
	if !ok {
		return seatPrice{}, false
	}
	peak := pr.Peak.At(at)
	pr = pr.In(at)
	return seatPrice{in: pr.Input, out: pr.Output, cache: pr.CacheRead, peak: peak}, true
}

// sameUnit is whether Cheapest can rank cs by their prices: always for a
// chat, whose models are all priced by the token; for a media request only
// when those that cost something are priced by the same thing
// (seatPrice.by). One with no price known goes last either way.
func sameUnit(cs []candidate, price map[string]seatPrice) bool {
	by, some := "", false
	for _, c := range cs {
		if !c.media {
			continue
		}
		pr, ok := price[c.restID()]
		switch {
		case !ok, pr.free:
		case some && pr.by != by:
			return false
		default:
			by, some = pr.by, true
		}
	}
	return true
}

type allowanceKey struct {
	rest, model string
}

func (c *candidate) allowanceKey() allowanceKey {
	return allowanceKey{c.rest, c.model}
}

type left struct {
	used float64
	// freePlan: a Remote magpie's member whose card is of an account
	// signed in to a free plan there (provider.RemoteSeat), or any
	// account holding free quota not used up, on whatever plan
	// (provider.Allowance.FreeLeft); this magpie's own accounts' plans
	// are told by Account.Plan
	freePlan bool
	// weekLow: used is at lowShare or more for its budget windows alone,
	// no rate cap of it near full (Allowance.CapUsed, routes.Seat.WeekLow)
	weekLow bool
	renews  []time.Time
	// fullest: when the window used is the share of renews
	// (Allowance.Fullest), zero when not known
	fullest time.Time
	// fullestName: that window's name, when more than one counts the model
	fullestName string
	soon        []time.Time // renews as Smart ranks them (Allowance.Renewal)
	// unreached: how many of soon's windows Smart passes over, as they
	// can't be used up before they renew any more (Allowance.Unreached)
	unreached int
	lost      time.Time // when the first of what its windows have left is lost (Allowance.LostAt)
	lapsing   float64   // points of used lost soon unspent (Allowance.Lapsing)
	lapse     time.Time // when the soonest of what is left is lost (Allowance.Lapse)
	pace      float64   // weekly pace: share of its week left per hour until it renews
	due       time.Time // when the window that pace went by renews; zero when not known
	// restarts: when an auto-used reset starts its windows again
	// (Allowance.Restarts), zero when none will; dueRestart: due is that,
	// sooner than the window renews by itself; dueExpiry: due is when
	// credits in it expire, sooner than it renews (Allowance.Pace)
	restarts              time.Time
	dueRestart, dueExpiry bool
	// dueShort: pace went by a short window beside the week, due is when
	// it renews and dueLeft its own share left then (Allowance.PaceShort)
	dueShort bool
	dueLeft  float64
	// the count used is the share of, when the vendor counts it so
	// (Allowance.Count): amount of of, in unit
	amount, of float64
	unit       string
	// credits: a Codex account that goes on on its credits once its
	// allowance is used up (spendsCredits); first: one set to spend them
	// before another account (provider.CodexCreditsFirst)
	credits, first bool
	// bal is a prepaid wallet's balance in balUnit (Allowance.Left,
	// #3950); balIn says whose wallet it is, provider and unit, and is
	// empty when no balance was told: routes.Seat.LeftIn
	bal            float64
	balUnit, balIn string
}

// learns: c is a subscription whose allowance isn't known yet, of an agent
// that tells it as it answers (Claude Code's rate_limit_event; a ChatGPT
// account's x-codex-* headers, provider.NoteCodexLimits). A Codex account
// only while it hasn't answered lately (codexAnswered): its reply makes it
// known when it tells the week, and one that told nothing isn't sent
// every request first. Not known and kept after those known, an account
// whose usage can't be read was never sent one, under Use before expiry
// (a whole week ahead of it) and Smart alike (peterpark8527 on Discord).
func learns(c *candidate, lefts map[allowanceKey]left) bool {
	if _, known := lefts[c.allowanceKey()]; known || c.p.Account == nil {
		return false
	}
	switch c.p.Account.Agent {
	case "claude":
		return true
	case "codex":
		// only behind one known: of accounts none known, the order stands,
		// and no week is started before it is needed
		return len(lefts) > 0 && !codexAnsweredLately(c.p.Account.UsageAgent(), c.p.Account.User, time.Now())
	}
	return false
}

// weighAs orders one provider's candidates as its routing says, and tells
// what it went by: a plugin's accounts gone on past their windows on
// credits behind the others (creditsBehind), unless the user picks the
// account; with Sink on, those rate limited with quota left behind the
// others (sink.go). A group's heads keep the group's order: a member's
// trial is spent before the next member.
// With dry it is for a preview (PlanGroup): the routing's strategy
// orders cs from its pool's state and changes none of it (routes.Peek),
// another magpie's card isn't asked for again, and a strategy a plugin
// registered isn't run — it may keep state of its own — so its pool is
// left in its listed order.
func weighAs(p *provider.Provider, cs []candidate, model string, from provider.Protocol, dry bool) ([]candidate, weighing) {
	cs, wg := weighRouted(p, cs, model, from, dry)
	if !strings.HasPrefix(p.ID, provider.GroupPrefix) {
		cs, wg.behind = behindOthers(cs, time.Now())
	}
	if sinks(p.Sink, p.Routing) {
		cs = sinkLast(cs)
	}
	return cs, wg
}

func routingOf(routing string) string {
	if routing == "" || provider.GroupRouting(routing) && routes.Served(routing) {
		return routing
	}
	return provider.Ordered
}

func keepsWeek(routing string) bool { return routingOf(routing) == "" }

func goesRound(routing string) bool { return routingOf(routing) == provider.Rotate }

// weighRouted is weigh by the routing alone.
func weighRouted(p *provider.Provider, cs []candidate, model string, from provider.Protocol, dry bool) ([]candidate, weighing) {
	var wg weighing
	if len(cs) == 0 {
		return cs, wg
	}
	// each account's own agent's: a group weighs accounts of several. One
	// alone is weighed against nobody, but what it has left is still
	// told: the Routing page shows it (#1016)
	known := map[string]map[string]provider.Allowance{}
	now := time.Now()
	wg.lefts = map[allowanceKey]left{}
	for i := range cs {
		c := &cs[i]
		var a provider.Allowance
		var ok, free bool
		whose := c.p.ID       // whose wallet a balance is in
		m := c.windowsModel() // the model as its allowance counts it
		if c.p.IsRemoteMagpie() {
			// another magpie's: by the card of its provider serving the
			// model there, as last read from it (#6708, zzh11223311 on X);
			// read again in the background only when there is another to
			// weigh it against
			a, m, free, ok = remoteSeat(c.p, c.model, len(cs) > 1 && !dry)
		} else if c.p.Account == nil {
			// a key that reads its own windows is weighed by them as an
			// account is; any other key isn't known
			a, ok = keyAllowance(c.p)
		} else {
			ag := c.p.Account.UsageAgent()
			whose = ag
			if _, had := known[ag]; !had {
				known[ag] = allowances(ag)
			}
			a, ok = known[ag][c.p.Account.User]
		}
		if ok && a.Applies(m) {
			u, r := a.For(m, now)
			pc, due := a.Pace(m, now)
			amt, of, unit := a.Count(m, now)
			rs := a.Restarts(now)
			l := left{used: u, renews: r, fullest: a.Fullest(m, now), fullestName: a.FullestName(m, now), soon: a.Renewal(m, now), lost: a.LostAt(m, now), unreached: a.Unreached(m, now), lapse: a.Lapse(m, now), lapsing: a.Lapsing(m, now), pace: pc, due: due, amount: amt, of: of, unit: unit,
				restarts: rs, dueRestart: !rs.IsZero() && due.Equal(rs), credits: spendsCredits(&c.p, a)} // one not known counts as unused
			l.dueExpiry = !l.dueRestart && !l.lapse.IsZero() && due.Equal(l.lapse)
			l.dueLeft, l.dueShort = a.PaceShort(m, now)
			l.weekLow = u >= lowShare && u < usedShare && a.CapUsed(m, now) < lowShare
			l.first = l.credits && c.p.Account.UsageAgent() == "codex" && provider.CodexCreditsFirst(c.p.Account.User)
			if b, bu, has := a.Left(m); has {
				// a wallet's figure is weighed only against the same
				// provider's in the same unit (routes.Seat.LeftIn)
				l.bal, l.balUnit, l.balIn = b, bu, whose+"\x00"+bu
			}
			l.freePlan = free || a.FreeLeft(m)
			wg.lefts[c.allowanceKey()] = l
		}
	}
	if len(cs) < 2 {
		return cs, wg
	}
	// the routing's strategy orders them (internal/routes): Smart, or one
	// a plugin registered; one not registered leaves them in their order
	st, ok := routes.Find(p.Routing)
	if ok && dry {
		st, ok = builtinStrategy(p.Routing)
	}
	if !ok {
		return cs, wg
	}
	seats := make([]routes.Seat, len(cs))
	for i := range cs {
		c := &cs[i]
		l, known := wg.lefts[c.allowanceKey()]
		pace := l.pace
		if !known && c.p.Account != nil {
			pace = provider.FreshPace
		}
		seats[i] = routes.Seat{Key: c.rest, Account: c.p.Account != nil, Known: known, Learns: learns(c, wg.lefts),
			Used: l.used, WeekLow: l.weekLow, Soon: l.soon, Lost: l.lost, Unreached: l.unreached, Lapse: l.lapse, Lapsing: l.lapsing, Pace: pace, Resting: c.rests(), Credits: l.credits, First: l.first,
			Trial: l.credits && c.p.Account != nil && strings.HasPrefix(c.p.Account.UsageAgent(), "plugin:"),
			Left:  l.bal, LeftIn: l.balIn, Spent: spentRest(c), Lead: c.p.UseFirst}
	}
	pool := p.ID
	if dry {
		pool = routes.Peek(pool)
	}
	order := routes.Apply(st, pool, seats)
	out := make([]candidate, 0, len(cs))
	for _, i := range order {
		out = append(out, cs[i:i+1]...)
	}
	cs = out
	if st.Exact {
		return cs, wg
	}
	if p.Account == nil {
		sort.SliceStable(cs, func(i, j int) bool { return keyFit(&cs[i].p, cs[i].model, from) < keyFit(&cs[j].p, cs[j].model, from) })
	}
	return cs, wg
}
