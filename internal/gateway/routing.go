package gateway

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/egress"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
	"github.com/yetone/magpie/internal/settings"
)

// servedCandidate records an answer and ends both the provider's rest and,
// when it has one, the candidate's model-specific rest.
func servedCandidate(c *candidate) {
	clearRest(c.restKey())
	if id := c.restID(); id != c.restKey() {
		clearRest(id)
	}
	provider.NoteServed(c.p, time.Now())
	provider.Unretire(c.p.ID, c.model)
}

// clearRest wakes a candidate that just answered, whether it was tried after
// a provider rest or after a model-specific rest.
func clearRest(key string) {
	restingUntil.Lock()
	delete(restingUntil.m, key)
	delete(restingUntil.note, key)
	restingUntil.Unlock()
	clearNotice(key) // it answered: its limit is over
}

const (
	longestWait  = time.Hour
	longestQuota = 8 * 24 * time.Hour
)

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

// Rest is the quota window or an older rest recorded in a route.
type Rest struct {
	Why      string    `json:"why"`    // failCredit, failQuota, failRate, failOther
	Status   int       `json:"status"` // what it answered
	Until    time.Time `json:"until"`
	By       string    `json:"by"`
	Failures int       `json:"failures,omitempty"`
	Key      string    `json:"key,omitempty"`
	Model    string    `json:"model,omitempty"`
	Link     string    `json:"link,omitempty"`
	Vendor   string    `json:"vendor,omitempty"`
	Probed   bool      `json:"probed,omitempty"`
	Error    string    `json:"error,omitempty"`
	Rate     bool      `json:"rate,omitempty"`

	agent, user string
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

func eased(agent, user string, room func(model string) bool) {
	restingUntil.Lock()
	defer restingUntil.Unlock()
	now := time.Now()
	for k, r := range restingUntil.note {
		if !easedAsks(r, agent, user) || !room(r.Model) {
			continue
		}
		askOnRenewalLocked(k, now)
	}
}

func easedAsks(r Rest, agent, user string) bool {
	return r.agent == agent && strings.EqualFold(r.user, user) && r.Why == failQuota && r.By == "resets"
}

// restarted lifts what a reading's word alone may not: the rests the
// vendor itself gave the time of. Told as renewed is, when a window
// stands started again in fact, or a reset was spent.
func restarted(agent, user string) {
	liftRests(agent, user, true)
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
		if !easedAsks(r, agent, user) {
			continue
		}
		if !vendorTill {
			askOnRenewalLocked(k, now)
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
	defer saveDropped() // after the lock is let go
	restingUntil.Lock()
	defer restingUntil.Unlock()
	now := time.Now()
	for k, r := range restingUntil.note {
		if !easedAsks(r, agent, user) || !named(restingUntil.m[k]) {
			continue
		}
		delete(restingUntil.m, k)
		delete(restingUntil.note, k)
		liftedLocked(k, now)
	}
	dropOver(agent, user, now, func(n LimitNotice) bool { return !n.Until.IsZero() && named(n.Until) })
}

func askOnRenewalLocked(k string, now time.Time) {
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
		if !easedAsks(r, agent, user) {
			continue
		}
		delete(restingUntil.m, k)
		delete(restingUntil.note, k)
		liftedLocked(k, now)
	}
	restingUntil.Unlock()
	saveDropped()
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
	delete(restingUntil.m, key)
	delete(restingUntil.note, key)
	liftedLocked(key, time.Now())
	restingUntil.Unlock()
	saveDropped()
	s.trace.lifted()
	s.lanes.signal() // a request waiting in a full lane may go to it now (waitMate)
	return ok
}

// UnrestAll lifts every rest of what rests by key: its own and each of its
// models' (restID, key/model). A key whose value was replaced (#1869) is
// asked again for all of them. It returns how many it lifted.
func (s *Server) UnrestAll(key string) int {
	restingUntil.Lock()
	n, now := 0, time.Now()
	for k := range restingUntil.m {
		if k == key || strings.HasPrefix(k, key+"/") {
			delete(restingUntil.m, k)
			delete(restingUntil.note, k)
			liftedLocked(k, now)
			n++
		}
	}
	liftedLocked(key, now)
	restingUntil.Unlock()
	// and the notices of its models whose rests ended already
	for _, n := range LimitNoticesUnder(key + "/") {
		if dropNotice(n.Key) {
			noticesDropped.Store(true)
		}
	}
	saveDropped()
	s.trace.lifted()
	s.lanes.signal() // a request waiting in a full lane may go to it now (waitMate)
	return n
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

// Once the reply has started, a named upstream error changes the route
// and usage status, never the HTTP status already sent to the agent (#4855).
func (s *Server) finishStreamFailure(a *generationAttempt) {
	c, h, call, t := a.member, a.reply, a.call, a.try
	text := readError([]byte(call.Error))
	status := failedNamed(h.header, namedStatus(text.raw))
	if status == 0 && h.first.first == 0 && h.first.think == 0 && !h.first.upThought {
		switch call.Usage.ErrType {
		case "context_length_exceeded":
			status = http.StatusBadRequest
		case "server_error":
			status = http.StatusBadGateway
		}
	}
	if status >= 400 {
		call.Status, t.Status = status, status
	}
	t.Fail = text.failureLabel(c, call.Status, call.Usage.ErrType)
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

const (
	askedTwiceHeader  = "X-Magpie-Asked-Twice"
	refusedHeader     = "X-Magpie-Refused"
	resetsHeader      = "X-Magpie-Resets-At"
	namedStatusHeader = "X-Magpie-Named-Status"

	keyLimitThereHeader = "X-Magpie-Key-Limit-There"
	answeredThereHeader = "X-Magpie-Answered-There"
	shapeToldHeader     = "X-Magpie-Shape-Told"
	zdrHeader           = "X-Magpie-ZDR-Refused"
)

// failedNamed is status, or the status a relayed stream's error frame named
// for itself (#4855, namedStatusHeader), which the failure reads as.
func failedNamed(h http.Header, status int) int {
	if n, err := strconv.Atoi(h.Get(namedStatusHeader)); err == nil && n >= 400 && n < 600 {
		return n
	}
	return status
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

func servedSideKey(c *candidate) {
	if c.p.Account == nil && c.p.Key != "" {
		provider.NoteServed(c.p, time.Now())
	}
}
