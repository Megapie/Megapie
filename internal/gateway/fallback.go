package gateway

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/lazy"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

type candidate struct {
	p     provider.Provider
	model string
	rest  string // what rests after a failure: the provider, or one of its keys
	// media, decides say what the request is when it isn't a chat: one for
	// an image, a video, speech, a transcription, an embedding or a rerank,
	// or a decision (weighRouted)
	media, decides bool
	// size is the request's body as the agent sent it, in bytes, for Speed
	// first to count its upload (speed.go); 0 for one it doesn't
	size int
	// effort is the reasoning the group's member it is of is fixed at
	// ("provider/model:low"); "" for one that follows the agent or the group
	effort string
	// fast is set on an agent's fast pick (fastPick), ultra on one sent
	// Ultrafast (#1954)
	fast, ultra bool
	// rank is its place in its provider's own list of accounts or keys,
	// the order the provider's page shows and a drag sets (#217)
	rank int
	// capped is set on an account left out as held at its usage cap
	capped *capHold
	// letPast is set on an account a reset was just spent for
	// (autoReset): let in past its usage cap on purpose, so not held
	// there as it is tried though a reading still says it is at it.
	// Another account at its cap as its try begins came to it after it
	// was planned, and is held (#6958)
	letPast bool
	// pastCap is set on one at or past the usage cap set on it, which
	// holds no request that passes the caps (provider.Provider.CapsPassed)
	pastCap bool
	// noURL is the protocol its provider's keys are all set to that the
	// provider has no URL for (#1702): the provider is tried whole, on the
	// URLs it has, and the routing trace says why
	noURL provider.Protocol
	// member is the member of the group asked for it is of, as the group
	// spells it (Member.Path[0]): a group in the group is one member.
	// place is that member's place in the group's list, 1 for its first,
	// 0 for one not of a group (planGroup): what the user put first is
	// what a member listed after it stands in for (standsInFor)
	member string
	place  int
	// rerouted is when the user last changed, in the group asked for or
	// in one of its groups this one is reached through, how it routes or
	// what it lists ahead of this one (provider.Member.ReroutedAt)
	rerouted time.Time
	// caps are the caps on requests at once (Group.Caps) of the members
	// it is of, the group asked for's first and a group in it's after:
	// each a lane of its own, taken before its key's or account's
	// (memberLanes)
	caps []memberCap
	// reserve is set, to the provider's AtOnce, on an account or key held
	// back past the first that many (keepAtOnce): tried after them, never
	// given a request for want of a slot (laneMate) nor kept on by a
	// conversation (affine)
	reserve int
	// off is an account or key the user turned off, sent a request pinned
	// to it (pinOff): its failure rests nothing, as a test sent to it
	// writes nothing, and routing goes on leaving it out
	off bool
}

// capHold is how an account is held at its usage cap: the cap of the
// fullest window at or past its own cap, that window's share used, and when the last such window
// renews (zero when one doesn't say). noCredits: it is a Codex account
// held at 100% as it is set not to spend its credits (cap is 100 then),
// or with extra a Claude account as it is set not to spend extra usage
// (provider.ClaudeExtraUsage) or its extra usage is at its cap, or with
// wallet a plugin's account as it isn't let spend its vendor's wallet past
// the plan (provider.HoldsWallet).
type capHold struct {
	cap  float64
	used float64
	// amount: held at a window's fixed amount (provider.CapHold.Amount),
	// count of it used, in unit
	amount, count float64
	unit          string
	back          time.Time
	noCredits     bool
	extra         bool
	wallet        bool
	// unread: held by a careful provider as its usage can't be told, why
	// (carefulDoubt), cap then the account's own
	unread string
	// turn: held short of cap, as a turn there is taken to spend this
	// many points, and those come back no reading has yet (nearCapHeld);
	// ahead of it what those are taken to spend
	turn, ahead float64
	// spend: a key held at the spend cap set on it (provider.SpendCap),
	// cap then 100 and used the share of it spent
	spend *spendHold
	// window: the window holding it (provider.CapHold.Window), own when
	// the cap there is that window's own; spends: what the account is
	// set to spend past its vendor's 100% ("credits", "extra usage"),
	// which a cap below 100 holds it before (zwm_vincent on X: credits
	// on, a 99% cap, every turn refused at 98%)
	window string
	own    bool
	spends string
	// pace: held by the pace that window is kept to (provider.CapHold.Pace):
	// cap is then the share of its time gone by, back when time catches up
	pace bool
}

// capHoldOf is the hold h of the account a, its caps caps, puts on it:
// the window and the cap there, and what a cap the user set keeps it from
// spending past its vendor's 100%.
func capHoldOf(h *provider.CapHold, a *provider.Account, caps provider.WindowCaps) *capHold {
	id, plugin := strings.CutPrefix(a.UsageAgent(), "plugin:")
	wallet := plugin && provider.WalletPastPlan(id)
	out := &capHold{cap: h.Cap, used: h.Used, back: h.Back, noCredits: h.Credits, extra: h.Credits && a.Agent == "claude", wallet: h.Credits && wallet, amount: h.Amount, count: h.Count, unit: h.Unit, window: h.Window, own: h.Own, pace: h.Pace}
	if !h.Credits && !h.Pace && !caps.Credits {
		switch {
		case a.Agent == "codex":
			out.spends = "credits"
		case a.Agent == "claude":
			out.spends = "extra usage"
		case wallet:
			out.spends = "wallet balance"
		}
	}
	return out
}

// spendHold is how a key is held at its spend cap: the cap, what magpie
// counted spent in its period, and the period (its start for one in all).
// amount and cur are the cap as the user typed it and its currency, so a
// cap set in yuan is told in yuan; rate is the yuan a dollar counted at.
type spendHold struct {
	usd, spent float64
	period     string
	since      time.Time
	amount     float64
	cur        string
	rate       float64
	// budget: the provider's budget, not a key's spend cap
	// (provider_budget.go); flight what requests under way are held at
	// in it
	budget bool
	flight float64
	// unread: why what was spent can't be told (usage.LogFault), "" when
	// it can
	unread string
	// tokens: a budget of tokens (usd 0), tokensUsed of it used and
	// tokensFlight held by requests under way; cacheReads that they count
	tokens, tokensUsed, tokensFlight int64
	cacheReads                       bool
}

// spendHeld is how the key k of p is held at the spend cap set on it at
// now, nil when it has none or is below it. One whose spend can't be told
// is held too, as a provider at a budget is (budgetHoldOf).
func spendHeld(p *provider.Provider, k provider.KeyAccount, now time.Time) *capHold {
	sc, ok := p.KeySpendCap(provider.KeyID(k.Key))
	if !ok {
		return nil
	}
	start, reset := sc.Window(now)
	spent, err := usage.KeySpent(provider.KeyID(k.Key), start, reset)
	if err == nil && spent < sc.USD {
		return nil
	}
	amount, cur := sc.Amount()
	sp := &spendHold{usd: sc.USD, spent: spent, period: sc.Period, since: start}
	if sc.CNY != nil {
		// a cap typed in yuan is told in yuan, at the rate it was set at
		sp.amount, sp.cur, sp.rate = amount, cur, sc.Rate
	}
	if err != nil {
		reset, sp.unread = now.Add(budgetUnreadRetry), err.Error()
	}
	return &capHold{cap: 100, used: 100 * spent / sc.USD, back: reset, spend: sp}
}

// keyCapHeld is how the key k of p is held at the usage cap set on it (the
// share of its own windows, provider/account_caps.go) for model at now, nil
// when nothing holds it. A key whose windows aren't known (not read yet, or
// the read failed) is not held: unknown is not spent.
func keyCapHeld(p *provider.Provider, k provider.KeyAccount, model string, now time.Time) *capHold {
	h := p.KeyCapHeld(k, model, now, keyAllowance)
	if h == nil {
		return nil
	}
	out := &capHold{cap: h.Cap, used: h.Used, back: h.Back, amount: h.Amount, count: h.Count, unit: h.Unit}
	if h.Pace {
		// which window is told: nothing else says what it is ahead in
		out.window, out.own, out.pace = h.Window, true, true
	}
	return out
}

// label names a candidate in a call's record: the provider, and the
// account or key when it has several on, as each is shown (AccountShown,
// KeyShown). Display only: nothing matches on it.
func (c *candidate) label() string {
	if c.rest == c.p.ID {
		return c.p.ID
	}
	if c.p.Account != nil {
		return c.p.ID + " (" + c.p.AccountShown(c.p.Account.User) + ")"
	}
	return c.p.ID + " (" + provider.KeyShown(c.p.KeyName, c.p.Key) + ")"
}

// restKey is what a candidate rests by: an account by its user, whether
// or not the agent is signed in to it — magpie can sign Codex in to the
// next account when the one it is on is out, and the one out stays out.
func (c *candidate) restKey() string {
	if a := c.p.Account; a != nil && a.User != "" {
		return c.p.ID + "@" + strings.ToLower(a.User)
	}
	return c.rest
}

// seat is the candidate as one of a group's members has it: its key or
// account, the model, and the effort the member is fixed at.
func (c *candidate) seat() string {
	return provider.WithMemberEffort(c.rest+"/"+c.model, c.effort)
}

func (c *candidate) isOpenRouterFree() bool {
	return c.p.VendorPreset() == "openrouter" && strings.HasSuffix(c.model, ":free")
}

func (c *candidate) restID() string {
	return c.restKey() + "/" + c.model
}

// who is the key or account itself, however many the provider has on: a
// provider's one key rests as the provider, and as itself once another
// is added, and a conversation it answered stays with it all the same.
// An account is its user, signed in to or not: rest names the one the
// agent is on by the provider's id alone, which a switch of the agent's
// account hands to another (#209).
func (c *candidate) who() string {
	if c.p.Account == nil && c.p.Key != "" {
		return c.p.ID + "#" + provider.KeyID(c.p.Key)
	}
	return c.restKey()
}

// remoteUpstream is, for a remote magpie's model, the provider there that
// serves it, its id's first part (anthropic of anthropic/claude-…), or a
// group of the remote's, its whole id; "" for any other provider's model,
// and for a remote's model named without one. The remote magpie is one
// key here, but each of its providers is a vendor of its own, with its
// own cache and its own seals (fremontdango on Discord: a group of one
// model from two of the remote's providers kept a conversation on the
// second when the first was resting, as one account, where the same
// group on the remote moved it as gone).
func remoteUpstream(p provider.Provider, model string) string {
	if !p.IsRemoteMagpie() {
		return ""
	}
	if strings.HasPrefix(model, provider.GroupPrefix) {
		return model
	}
	up, _, _ := strings.Cut(model, "/")
	if up == model {
		return ""
	}
	return up
}

// sameVendor says whether c is with the vendor that who, asked for model,
// was: the same key or account, and behind a remote magpie the same
// provider there. With no model known (an answer the usage log has) it
// is the key or account alone.
func (c *candidate) sameVendor(who, model string) bool {
	return c.who() == who && (model == "" || remoteUpstream(c.p, c.model) == remoteUpstream(c.p, model))
}

func perKeyBarred(p *provider.Provider, model string, from provider.Protocol) (out, aside, left, barred []candidate) {
	return (&planned{}).keys(p, model, from)
}

// keepAtOnce keeps, of a provider's accounts or keys routed over, the
// first n in the user's own order (rank, the order the provider's page
// shows and a drag sets), and holds the rest back as reserves: tried after
// them, the way a key for another protocol is (aside), and marked so
// (candidate.reserve). 01huadalang on Discord: ZCode bans the address
// that three of its accounts are used from at once, while two are let
// be, and In order alone still spread over all three under load (a full
// lane gave way to the next account, laneMate, and every busy refusal
// rested one). The ones kept are those not resting first, so an account
// at the end of its quota hands its seat to the next in the list, and
// gets it back once it is back; those resting fill seats only when fewer
// than n are not, and those signed out only after them (signed_out.go).
// The user's order, not routing's, says who is first, so the set stays the
// same request to request under In turn or By usage. n of 0 keeps them all.
func keepAtOnce(n int, out, aside []candidate) ([]candidate, []candidate) {
	if n <= 0 || len(out)+len(aside) <= n {
		return out, aside
	}
	all := make([]*candidate, 0, len(out)+len(aside))
	for _, cs := range [][]candidate{out, aside} {
		for i := range cs {
			all = append(all, &cs[i])
		}
	}
	keep, byRank := accountsAtOnce(n, all)
	keptOf := func(cs []candidate, from int) []candidate {
		var kept []candidate
		for i := range cs {
			if keep[from+i] {
				kept = append(kept, cs[i:i+1]...)
			}
		}
		return kept
	}
	waiting := keptOf(aside, len(out))
	waiting = slices.Grow(waiting, len(all)-n)
	for _, i := range byRank {
		if !keep[i] {
			waiting = append(waiting, *all[i])
			waiting[len(waiting)-1].reserve = n
		}
	}
	return keptOf(out, 0), waiting
}

// The plan and a request looking again from a queue use the same
// selection. The queue only needs to know which accounts are held.
func accountsAtOnce(n int, all []*candidate) (keep []bool, byRank []int) {
	byRank = make([]int, len(all))
	for i := range byRank {
		byRank[i] = i
	}
	slices.SortStableFunc(byRank, func(a, b int) int { return all[a].rank - all[b].rank })
	const ready, rests, gone = 0, 1, 2
	signedOut := provider.SignedOut()
	state := make([]uint8, len(all))
	for i := range all {
		c := all[i]
		if _, resting := c.resting(); signedOut.Out(&c.p) {
			state[i] = gone
		} else if resting {
			state[i] = rests
		}
	}
	keep = make([]bool, len(all))
	kept := 0
	for _, st := range []uint8{ready, rests, gone} {
		for _, i := range byRank {
			if kept < n && state[i] == st {
				keep[i], kept = true, kept+1
			}
		}
	}
	return keep, byRank
}

// accountsOn are the accounts of p (signed in: p.Account) a request may
// take, in the user's order (provider.AccountsOn). A search API that
// signs in as a plugin's provider takes its accounts so too
// (search_signin.go).
func accountsOn(p provider.Provider, model string) []candidate {
	var all []candidate
	for _, a := range p.AccountsOn() {
		all = withAccount(all, &p, &a, model, nil, false)
	}
	return all
}

// withAccount is to with a, one of p's accounts, after it as a candidate
// for model; past is that its caps are passed for this once (pastCap).
//
//go:noinline
func withAccount(to []candidate, p *provider.Provider, a *provider.AccountOn, model string, capped *capHold, past bool) []candidate {
	rest := p.ID
	if !a.Own {
		rest += "@" + a.Account.User
	}
	return append(to, candidate{p: a.Provider, model: model, rest: rest, rank: a.Rank, capped: capped, pastCap: past})
}

// withKeyOn is withAccount of k, one of p's keys.
//
//go:noinline
func withKeyOn(to []candidate, p *provider.Provider, k *provider.KeyOn, model string, capped *capHold, past bool) []candidate {
	rest := p.ID
	if k.Of > 1 {
		rest += "#" + provider.KeyID(k.Key)
	}
	// written where it stays: a candidate is over 2 KB, and one made here
	// first, of a provider made here first, took three of them on the stack
	to = append(to, blank[:]...)
	c := &to[len(to)-1]
	c.p = *p
	c.p.TakeKey(&k.KeyAccount)
	c.model, c.rest, c.rank = model, rest, k.Rank
	c.capped, c.pastCap = capped, past
	return to
}

// blank is a candidate nothing is set on, for one written in its list.
var blank [1]candidate

// wholeProvider is p itself as the one candidate for model: held (capped),
// or with no URL for any of its keys.
//
//go:noinline
func wholeProvider(p *provider.Provider, model string, capped *capHold, noURL provider.Protocol) []candidate {
	return []candidate{{p: *p, model: model, rest: p.ID, capped: capped, noURL: noURL}}
}

// perKeyEvery is perKeyBarred with every account or key routed over, the
// provider's AtOnce aside. Which accounts or keys take the model, and in
// what order, is provider.AccountsFor and provider.KeysFor, which a
// model's test takes them from too (#4992); the usage and spend caps are
// the gateway's own.
func perKeyEvery(p *provider.Provider, model string, from provider.Protocol) (out, aside, left, barred []candidate) {
	if p.Account != nil {
		// an account at its usage cap is used up for routing until the
		// window it filled renews: never tried, so groups, fallbacks and
		// the other accounts take the request (provider/account_caps.go);
		// so is a Codex account at 100% set not to spend its credits
		// (provider/codex_credits.go)
		now := time.Now()
		caps := map[int]*capHold{}
		past := map[int]bool{}
		on, unlisted, off := p.AccountsFor(model, func(a provider.AccountOn) bool {
			h := capHeld(p, &a.Provider, model, now)
			if h != nil {
				caps[a.Rank] = h
			} else if p.CapsPassed {
				// what the caps would have held, for the trace
				past[a.Rank] = capPassed(p, &a.Provider, model, now)
			}
			return h != nil
		})
		for i := range on {
			a := &on[i]
			out = withAccount(out, p, a, model, nil, past[a.Rank])
		}
		for i := range unlisted {
			a := &unlisted[i]
			left = withAccount(left, p, a, model, nil, past[a.Rank])
		}
		for i := range off {
			a := &off[i]
			barred = withAccount(barred, p, a, model, caps[a.Rank], false)
		}
		return out, nil, left, barred
	}
	// a key at the spend cap set on it is used up for routing until the
	// period renews: never tried, so the other keys and the fallbacks
	// take the request (provider/key_spend.go)
	now := time.Now()
	// a provider at a budget set on it is used up for routing as a whole
	// until that period renews, its keys with it: the group's next member
	// and the fallbacks take the request (provider/budget.go, #1410)
	if h := budgetHeld(p, now); h != nil {
		return nil, nil, nil, wholeProvider(p, model, h, "")
	}
	spends := map[int]*capHold{}
	past := map[int]bool{}
	on, unlisted, off, noURL := p.KeysFor(model, func(k provider.KeyOn) bool {
		h := spendHeld(p, k.KeyAccount, now)
		if h == nil {
			h = keyCapHeld(p, k.KeyAccount, model, now)
		}
		if h != nil {
			spends[k.Rank] = h
		} else if p.CapsPassed {
			// what the caps would have held, for the trace
			past[k.Rank] = keyCapPassed(p, k.KeyAccount, model, now)
		}
		return h != nil
	})
	for i := range off {
		k := &off[i]
		barred = withKeyOn(barred, p, k, model, spends[k.Rank], false)
	}
	if len(on) == 0 && len(barred) > 0 {
		return nil, nil, nil, barred
	}
	if len(on) == 0 {
		// every key is set to a protocol the provider has no URL for (or
		// it has none on): the provider as it is, on the URLs it has,
		// marked so Routing says so rather than sending it there quietly
		return wholeProvider(p, model, nil, noURL), nil, nil, nil
	}
	for i := range on {
		k := &on[i]
		out = withKeyOn(out, p, k, model, nil, past[k.Rank])
	}
	var rest []candidate
	for i := range unlisted {
		k := &unlisted[i]
		rest = withKeyOn(rest, p, k, model, nil, past[k.Rank])
	}
	sort.SliceStable(out, func(i, j int) bool { return keyFit(&out[i].p, model, from) < keyFit(&out[j].p, model, from) })
	same := func(c *candidate) bool { return c.p.KeyProtocol == out[0].p.KeyProtocol }
	pool := out
	for i := range out {
		if same(&out[i]) {
			continue
		}
		// the first set aside: those before it are the pool
		pool = append(out[:0:0], out[:i]...)
		for j := i; j < len(out); j++ {
			if same(&out[j]) {
				pool = append(pool, out[j:j+1]...)
			} else {
				aside = append(aside, out[j:j+1]...)
			}
		}
		break
	}
	return pool, aside, rest, barred
}

// keyFit ranks how well a key suits a request, best first: 0 fits, 1 needs
// the request translated, 2 is made for another vendor's models.
func keyFit(q *provider.Provider, model string, from provider.Protocol) int {
	if q.KeyProtocol == "" {
		return 0
	}
	switch modelFamily(model) {
	case provider.Anthropic:
		if q.KeyProtocol == provider.Anthropic {
			return 0
		}
		return 2
	case provider.Chat:
		if q.KeyProtocol != provider.Anthropic && q.KeyProtocol != provider.Gemini {
			return 0
		}
		return 2
	case provider.Gemini:
		// a key made for the Gemini API before any other (corddis_114
		// on Discord); the others keep their order behind it
		if q.KeyProtocol == provider.Gemini {
			return 0
		}
		if q.Base(from) != "" {
			return 1
		}
		return 2
	}
	if q.Base(from) != "" {
		return 0
	}
	return 1
}

// modelFamily is the protocol a model is at home in, when its name says:
// Anthropic for Claude, Chat (standing for OpenAI's) for GPT and the o-series,
// Gemini for Gemini.
func modelFamily(model string) provider.Protocol {
	m := strings.ToLower(model)
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	switch {
	case strings.HasPrefix(m, "claude"):
		return provider.Anthropic
	case strings.HasPrefix(m, "gpt-"), strings.Contains(m, "codex"), len(m) > 1 && m[0] == 'o' && m[1] >= '1' && m[1] <= '9':
		return provider.Chat
	case strings.HasPrefix(m, "gemini"):
		return provider.Gemini
	}
	return ""
}

// candidates is the primary and then its fallbacks, each provider's keys
// or accounts as its routing orders them, those resting after a recent
// failure moved behind the rest.
func (s *Server) candidates(p provider.Provider, model string, from provider.Protocol) []candidate {
	out, _ := s.plan(p, model, from)
	return out
}

// plan is candidates, and for the routing trace what each stood where it
// did by, and those left out.
func (s *Server) plan(p provider.Provider, model string, from provider.Protocol) ([]candidate, planned) {
	return planFor(&p, model, from, planned{})
}

// Filter accounts before weighing. Ranking multiple remote keys
// refreshes their usage cards with the keys themselves.
func (pl *planned) keys(p *provider.Provider, model string, from provider.Protocol) (out, aside, left, barred []candidate) {
	out, aside, left, barred = perKeyEvery(p, model, from)
	if pl.making && listsCantName(*p) {
		// Its account editor lists chat models only. It cannot name the
		// image models, but usage caps still apply to them.
		for _, c := range barred {
			if c.capped == nil {
				left = append(left, c)
			}
		}
		barred = lessThose(barred, func(c *candidate) bool { return c.capped == nil })
	}
	if pl.accounts != nil {
		off := func(c *candidate) bool { return !accountAllowed(*pl.accounts, &c.p) }
		out, aside, left, barred = lessThose(out, off), lessThose(aside, off), lessThose(left, off), lessThose(barred, off)
	}
	if pl.making {
		aside, left = append(aside, left...), nil
	}
	out, aside = keepAtOnce(p.AtOnce(), out, aside)
	return out, aside, left, barred
}

func planFor(p *provider.Provider, model string, from provider.Protocol, pl planned) ([]candidate, planned) {
	cs, aside, left, barred := pl.keys(p, model, from)
	for i := range cs {
		cs[i].media, cs[i].decides, cs[i].size = pl.media, pl.decides, pl.size
	}
	pl.left = append(pl.left, barredOf(barred, p, false, from)...)
	pl.held = append(pl.held, creditsHeld(barred)...)
	pl.capped = append(pl.capped, capHeldOnly(barred)...)
	cs, wg := weighAs(p, cs, model, from, false)
	for i := range cs {
		pl.order = withWeighed(pl.order, &cs[i], p, &wg, false, from)
		pl.order[len(pl.order)-1].Turn = i == 0 && goesRound(p.Routing) && len(cs) > 1
	}
	pl.order = append(pl.order, asideOf(aside, p, false, from)...)
	cs = append(cs, aside...)
	for i := range left {
		pl.left = withWeighed(pl.left, &left[i], p, &weighing{}, false, from)
		last := len(pl.left) - 1
		pl.left[last].Unlisted = true
		pl.unlisted = append(pl.unlisted, left[i:i+1]...)
		pl.unlistedW = append(pl.unlistedW, pl.left[last:]...)
	}
	return restLast(cs, pl)
}

// standInsOut leaves out, of cs in the order planned (before a failure
// rests one or a rate limit sinks it, so a local model that is down still
// counts as first), each key or account of a provider set never to take
// another model's request (provider.NoStandIn) that comes after one of a
// provider not so set, and says so on left (sonnnnnnnnnnnna on X: a local
// uncensored model that fails must not hand its request to a vendor that
// bans for it). other is true when the request went first to a provider
// not so set, which may have nothing planned (its model off, its accounts
// at their caps), and comes back true once one such was seen. order is
// cs's rows, as restLast takes them.
func standInsOut(cs []candidate, order, left []Weighed, other bool) ([]candidate, []Weighed, []Weighed, bool) {
	// a candidate is some 3 KB: a list nothing is left out of goes on as
	// it is
	stands, seen := false, other
	for i := range cs {
		none := cs[i].p.NoStandIn
		stands, seen = stands || none && seen, seen || !none
	}
	if !stands {
		return slices.Clip(cs), slices.Clip(order), left, seen
	}
	keep := cs[:0:0]
	kept := order[:0:0]
	for i, c := range cs {
		if !c.p.NoStandIn {
			other = true
		} else if other {
			w := order[i]
			w.StandIn, w.Unlisted = true, true
			left = append(left, w)
			continue
		}
		keep, kept = append(keep, c), append(kept, order[i])
	}
	return keep, append(kept, order[len(cs):]...), left, other
}

// planGroup is plan for a routing group: every member's keys or accounts
// weighed together as the group's routing says — in order, member by
// member, each as its own provider's routing orders it; else all as one,
// so a subscription whose allowance renews soonest goes first whichever
// provider it is of, but for a provider set to route another way, which
// is planned as a group in the group is (ownRouting). A group in the group is planned by its own routing
// alone, whatever the group's (#576): in order, in its place; else as
// one, weighed with the rest by the one it would try first, and tried
// whole where that one goes — the group's routing picks between its
// groups, never within them. A group in the group sinks by its own Sink
// too, within its own order (#2255), before g's Sink orders the whole.
func (s *Server) planGroup(g provider.Group, ms []provider.Member, from provider.Protocol) ([]candidate, planned) {
	return planGroupAs(g, ms, from, false)
}

// planGroupAs is planGroup, dry for a preview (PlanGroup): every pool's
// strategy, the group's and each member's, orders from its state and
// changes none of it (weighAs). A dry preview has no request carrying
// heldByGroup, so it holds to g's own accounts (Group.Accounts) here as
// planFallbackGroup does (abcd___1 on Discord).
func planGroupAs(g provider.Group, ms []provider.Member, from provider.Protocol, dry bool) ([]candidate, planned) {
	return planGroupFor(g, ms, from, planned{dry: dry})
}

// planGroupFor is planGroup of the request pl says: a preview's (dry), a
// media one's, a decision's.
func planGroupFor(g provider.Group, ms []provider.Member, from provider.Protocol, pl planned) ([]candidate, planned) {
	pl.routing, pl.grouped = g.Routing, true
	var asides []candidate
	var wAsides []Weighed
	var hold []provider.Group
	if pl.dry && len(g.Accounts) > 0 {
		hold = []provider.Group{g}
	}
	out := planMembers(g, ms, from, &pl, &asides, &wAsides, hold)
	// a member never another's stand-in goes only where the group's
	// first, or those before it, are so set too
	var other bool
	out, pl.order, pl.left, other = standInsOut(out, pl.order, pl.left, false)
	asides, wAsides, pl.left, _ = standInsOut(asides, wAsides, pl.left, other)
	if peaks(g.Routing) {
		out, pl.order = peakBehind(out, pl.order, peakClock(), 0)
	}
	out, pl.order = append(out, asides...), append(pl.order, wAsides...)
	if len(out) == 0 {
		return nil, pl
	}
	placed(ms, out)
	placed(ms, pl.unlisted)
	return restLast(out, pl)
}

// placed sets each of cs's place: where its member is in ms, the group's
// models in the order its list has them.
func placed(ms []provider.Member, cs []candidate) {
	at := map[string]int{}
	for _, m := range ms {
		if at[m.ID] == 0 {
			at[m.ID] = len(at) + 1
		}
	}
	for i := range cs {
		cs[i].place = at[cs[i].member]
	}
}

func planMembers(g provider.Group, ms []provider.Member, from provider.Protocol, pl *planned, asides *[]candidate, wAsides *[]Weighed, hold []provider.Group) []candidate {
	keys := func(m *provider.Member) []candidate {
		cs, aside, left, barred := pl.keys(&m.Provider, m.Model, from)
		caps := memberCaps(g, *m)
		rerouted := m.ReroutedAt(&g)
		// a group held to some accounts (Group.Accounts) holds the member
		// to them: one it leaves out is said on the plan's left, held, as
		// a gateway key's are
		if slices.ContainsFunc(hold, func(h provider.Group) bool { return len(h.Accounts) > 0 }) {
			out := func(l []candidate) []candidate {
				return lessThose(l, func(c *candidate) bool {
					name := groupHeld(c, hold)
					if name == "" {
						return false
					}
					w := weighedAt(c, &m.Provider, &weighing{}, false, from)
					w.Held, w.HeldBy = true, name
					pl.left = append(pl.left, w)
					return true
				})
			}
			cs, aside, left, barred = out(cs), out(aside), out(left), out(barred)
		}
		for _, l := range [][]candidate{cs, aside, left, barred} {
			for i := range l {
				l[i].caps = caps
				l[i].rerouted = rerouted
				l[i].media, l[i].decides, l[i].size = pl.media, pl.decides, pl.size
				l[i].member = m.ID
			}
		}
		for _, w := range barredOf(barred, &m.Provider, false, from) {
			// it passed the group's hold above: one the group may use
			// (groupsHeldError, #8603)
			w.groupMay = true
			pl.left = append(pl.left, w)
		}
		pl.held = append(pl.held, creditsHeld(barred)...)
		pl.capped = append(pl.capped, capHeldOnly(barred)...)
		*asides = append(*asides, aside...)
		for _, w := range asideOf(aside, &m.Provider, false, from) {
			*wAsides = append(*wAsides, w)
		}
		for i := range left {
			w := weighedAt(&left[i], &m.Provider, &weighing{}, false, from)
			w.Unlisted = true
			pl.left = append(pl.left, w)
			pl.unlisted = append(pl.unlisted, left[i:i+1]...)
			pl.unlistedW = append(pl.unlistedW, w)
		}
		return cs
	}

	// Inspect each pool without advancing its cursor. Only the chosen
	// provider consumes a turn, regardless of how many keys it owns.
	type unit struct {
		m       *provider.Member
		raw, cs []candidate
		wg      weighing
	}
	units := make(map[string]unit, len(ms))
	var heads []candidate
	for i := range ms {
		m := &ms[i]
		raw := keys(m)
		if len(raw) == 0 {
			continue
		}
		cs, wg := weighAs(&m.Provider, raw, m.Model, from, true)
		head := firstAwake(cs)[0]
		units[head.seat()] = unit{m, raw, cs, wg}
		heads = append(heads, head)
	}
	if routingOf(g.Routing) != provider.Ordered {
		heads, _ = weighAs(&provider.Provider{ID: provider.GroupPrefix + g.ID, Routing: g.Routing}, heads, "", from, pl.dry || pl.withinTurn && g.Routing == provider.Rotate)
	}
	var out []candidate
	for i := range heads {
		c := &heads[i]
		u := units[c.seat()]
		route := u.m.Provider.Routing
		if i == 0 && !pl.dry && route == provider.Rotate && !pl.withinTurn {
			u.cs, u.wg = weighAs(&u.m.Provider, u.raw, u.m.Model, from, false)
		}
		for j := range u.cs {
			uc := &u.cs[j]
			w := weighedAt(uc, &u.m.Provider, &u.wg, false, from)
			w.Turn = i == 0 && j == 0 && ((g.Routing == provider.Rotate && len(heads) > 1) || (route == provider.Rotate && len(u.cs) > 1))
			pl.order = append(pl.order, w)
		}
		out = append(out, u.cs...)
	}
	return out
}

// firstAwake is the first of cs that isn't resting nor signed out, else
// the first: what a group in a group, or a provider routed its own way, is
// weighed by.
func firstAwake(cs []candidate) []candidate {
	for i := range cs {
		if !cs[i].rests() {
			return cs[i : i+1]
		}
	}
	return cs[:1]
}

// ownRouting: p, a model's provider in g, is routed by its own routing
// rather than weighed key by key with the rest of g. One left on Smart,
// the default, or routed as g is, is weighed with g's other keys and
// accounts as one pool, so a subscription whose allowance renews soonest
// goes first whichever provider it is of; one set another way keeps it,
// as the user set it, whatever g's routing.
func ownRouting(p provider.Provider, g provider.Group) bool {
	return p.Routing != "" && p.Routing != g.Routing
}

// capsSet is p with the usage caps the user set holding it, for a request
// that passes them (provider.Provider.CapsPassed): what they would hold.
func capsSet(p provider.Provider) provider.Provider {
	p.CapsPassed = false
	return p
}

// capPassed says whether the caps set on p's account would have held it,
// were they not passed (CapsPassed), for the trace.
//
//go:noinline
func capPassed(p, acct *provider.Provider, model string, now time.Time) bool {
	q, a := capsSet(*p), capsSet(*acct)
	return capHeld(&q, &a, model, now) != nil
}

// keyCapPassed is capPassed of a key.
//
//go:noinline
func keyCapPassed(p *provider.Provider, k provider.KeyAccount, model string, now time.Time) bool {
	q := capsSet(*p)
	return keyCapHeld(&q, k, model, now) != nil
}

// capHeld is how the account acct of p is held at its usage cap for
// model at now — a window at or past its own cap, else the account's, or
// ahead of the pace it is kept to — or
// at 100% as a Codex account set not to spend its credits or a Claude
// account not to spend extra usage; nil when
// nothing holds it or every window is below its share. Its windows
// are those last read (allowances), as smart routing weighs them.
func capHeld(p, acct *provider.Provider, model string, now time.Time) *capHold {
	h, _ := checkAccountCap(p, acct, model, now)
	return h
}

// A decision about the account's limit and the cost of pending turns
// uses the same reading, even if the provider refreshes it meanwhile.
type capReading struct {
	allowance provider.Allowance
	limits    provider.WindowCaps
	model     string
}

func accountLimits(p *provider.Provider, a *provider.Account, model string) (caps provider.WindowCaps, watch bool) {
	if a == nil {
		return provider.WindowCaps{}, false
	}
	caps = provider.HoldCaps(*p, a.Agent, a.User)
	if a.Agent == "codex" && provider.ChatGPTReviewFree(model, a.Plan) {
		// ChatGPT counts the call in no window. Credits may still hold
		// it at 100%, but no turn spends a share of the cap (#1593).
		return provider.WindowCaps{Credits: caps.Credits}, false
	}
	return caps, caps.HoldsAt()
}

func checkAccountCap(p, acct *provider.Provider, model string, now time.Time) (*capHold, capReading) {
	a := acct.Account
	caps, watch := accountLimits(p, a, model)
	if !caps.Holds() {
		return nil, capReading{}
	}
	al, known := allowances(a.UsageAgent())[a.User]
	m := acct.OwnModelID(model)
	if h := al.CapHeld(m, caps, now); h != nil {
		return capHoldOf(h, a, caps), capReading{}
	}
	if p.CapCareful && caps.HoldsAt() {
		if why := carefulDoubt(a, al, known, m, caps, now); why != "" {
			used, _ := al.For(m, now)
			return &capHold{cap: capShare(caps), used: used, unread: why}, capReading{}
		}
	}
	if !known || !watch {
		return nil, capReading{}
	}
	caps.Paces = nil
	return nil, capReading{al, caps, m}
}

// The trace keeps the original accounts and local read errors.
func toldTo(who access.Identity, ws []Weighed) []Weighed {
	return heldForKey(who.KeyID != "", refusalNames(who), ws)
}

func heldForKey(keyed bool, names *quotaScope, ws []Weighed) []Weighed {
	if !keyed || names == nil && !slices.ContainsFunc(ws, func(w Weighed) bool { return w.SpendUnread != "" }) {
		return ws
	}
	ws = slices.Clone(ws)
	for i := range ws {
		w := &ws[i]
		if w.SpendUnread != "" {
			w.SpendUnread = usage.LogUnreadable
		}
		if w.Who != "" && !names.names(w.Provider, w.AccountID) {
			w.Who = ""
		}
	}
	return ws
}

// cappedError says why a request for model went nowhere when every account
// that could take it is held at its usage cap, as the vendor's own refusal
// would when all are used up; the soonest one is back is the wait.
func cappedError(model string, ws []Weighed, now time.Time) (string, time.Time) {
	held, soonest := heldReasons(ws, now)
	if budgetOnly(ws) {
		if spendUnreadOnly(ws) {
			return fmt.Sprintf("budget unknown: every provider that serves %q has a budget set on it in MegaPie that can't be checked right now — %s. MegaPie reads its usage again in a minute; %s", model, strings.Join(held, "; "), budgetAdvice), soonest
		}
		// a budget of money is a spend magpie estimates; one of tokens is
		// the tokens its usage counted, no estimate (vkbr8958's mail)
		if !slices.ContainsFunc(ws, func(w Weighed) bool { return w.Budget && w.SpendCap > 0 }) {
			return fmt.Sprintf("budget reached: every provider that serves %q has used up a budget set on it in MegaPie%s — %s. MegaPie uses the provider again once that period renews; %s", model, orUnread(ws), strings.Join(held, "; "), budgetAdvice), soonest
		}
		return fmt.Sprintf("budget reached: every provider that serves %q has spent a budget set on it in MegaPie%s — %s. The spend is MegaPie's local estimate. MegaPie uses the provider again once that period renews; %s", model, orUnread(ws), strings.Join(held, "; "), budgetAdvice), soonest
	}
	if slices.ContainsFunc(ws, func(w Weighed) bool { return w.Capped > 0 && w.Budget }) {
		msg, _ := cappedError(model, slices.DeleteFunc(slices.Clone(ws), func(w Weighed) bool { return w.Budget }), now)
		var budgets []string
		for _, w := range ws {
			if w.Capped > 0 && w.Budget {
				r, _ := heldReasons([]Weighed{w}, now)
				budgets = append(budgets, r...)
			}
		}
		return msg + "; and " + strings.Join(budgets, "; ") + " (to use it, " + budgetAdvice + ")", soonest
	}
	if spendOnly(ws) {
		if spendUnreadOnly(ws) {
			return fmt.Sprintf("spend unknown: every key that serves %q has a spend cap set on it in MegaPie that can't be checked right now — %s. MegaPie reads its usage again in a minute; %s", model, strings.Join(held, "; "), spendAdvice), soonest
		}
		again := "once that period renews"
		if soonest.IsZero() {
			again = "once its cap is raised"
		}
		return fmt.Sprintf("spend cap reached: every key that serves %q has spent the spend cap set on it in MegaPie%s — %s. MegaPie uses it again %s; %s", model, orUnread(ws), strings.Join(held, "; "), again, spendAdvice), soonest
	}
	capped, noCredits := heldBy(ws)
	if slices.ContainsFunc(ws, func(w Weighed) bool { return w.SpendCap > 0 }) {
		msg, _ := cappedError(model, slices.DeleteFunc(slices.Clone(ws), func(w Weighed) bool { return w.SpendCap > 0 }), now)
		var spends []string
		for _, w := range ws {
			if w.SpendCap > 0 {
				r, _ := heldReasons([]Weighed{w}, now)
				spends = append(spends, r...)
			}
		}
		return msg + "; and " + strings.Join(spends, "; ") + " (to use it, " + spendAdvice + ")", soonest
	}
	if unread(ws) {
		return fmt.Sprintf("usage cap reached: every account that serves %q is held at the usage cap set on it in MegaPie, or held as its usage can't be told right now — %s. MegaPie reads it again at the next request and uses it once it is under its cap; %s, or turn off Check usage near the cap (Providers → the provider's accounts, or megapie provider pool <id> --careful off)", model, strings.Join(held, "; "), heldAdvice(ws)), soonest
	}
	switch {
	case !noCredits:
		return fmt.Sprintf("usage cap reached: every account that serves %q is held at the usage cap set on it in MegaPie — %s. MegaPie uses it again once %s; %s", model, strings.Join(held, "; "), heldUntil(ws, "that window"), heldAdvice(ws)), soonest
	case !capped:
		return fmt.Sprintf("usage limit reached: every account that serves %q has used up its allowance and is set in MegaPie not to spend %s — %s. MegaPie uses it again once that window renews; %s", model, notSpent(ws), strings.Join(held, "; "), heldAdvice(ws)), soonest
	}
	return fmt.Sprintf("usage limit reached: every account that serves %q is held by MegaPie — %s. MegaPie uses it again once %s; %s", model, strings.Join(held, "; "), heldUntil(ws, "that window"), heldAdvice(ws)), soonest
}

func checkpointCappedError(ctx context.Context, model string, cp checkpointWriter, ws []Weighed, now time.Time) (string, time.Time) {
	who := access.Caller(ctx)
	names := refusalNames(who)
	ws = heldForKey(who.KeyID != "", names, ws)
	writer, _ := names.restName(cp.Who)
	held, soonest := heldReasons(ws, now)
	return fmt.Sprintf("Account usage limit reached on the one account this conversation can go to for %q — %s. The conversation was compacted natively by %s. The routing mode cannot move it to another account. MegaPie uses it again once %s. To go on now, %s, or start a new conversation", model, strings.Join(held, "; "), writer, heldUntil(ws, "that window"), strings.TrimPrefix(heldAdvice(ws), "to go on now, ")), soonest
}

// heldUntil is what lets the accounts of ws held go on, as a refusal says
// it after "once": window renewing, for those at a share, time catching up
// with what was used for those ahead of their pace.
func heldUntil(ws []Weighed, window string) string {
	share, pace := false, false
	for _, w := range ws {
		if w.Capped > 0 {
			share, pace = share || !w.CapPace, pace || w.CapPace
		}
	}
	switch {
	case !pace:
		return window + " renews"
	case !share:
		return "time has caught up with its use"
	}
	return window + " renews, or time has caught up with its use"
}

// heldReasons is what holds each account of ws held at a share, and the
// soonest one is back.
func heldReasons(ws []Weighed, now time.Time) ([]string, time.Time) {
	var held []string
	var soonest time.Time
	for _, w := range ws {
		if w.Capped == 0 {
			continue
		}
		label := w.Name
		if name := w.shown(); name != "" {
			label += " (" + name + ")"
		}
		capText := provider.FormatCap(w.capShare())
		of := "a usage window"
		if w.CapWindow != "" {
			of = "its " + strconv.Quote(w.CapWindow) + " window"
		}
		s := fmt.Sprintf("%s is at %s%% of %s, past its %s%% cap", label, capUsedText(w.Used, w.capShare()), of, capText)
		if w.CapTurn > 0 && w.Used < w.capShare() {
			s = fmt.Sprintf("%s is at %s%% of %s, and its next turn would take it past its %s%% cap: %s", label, capUsedText(w.Used, w.capShare()), of, capText, capTurnWhy(w.CapTurn, w.CapAhead))
		}
		if w.CapPace {
			s = fmt.Sprintf("%s is at %s%% of %s and kept to its pace, with %s%% of its time gone by", label, capUsedText(w.Used, w.capShare()), of, capText)
		}
		var spends string
		if w.CapSpends != "" && !w.NoCredits && w.SpendCap == 0 && !w.Budget && w.Unread == "" {
			// set to spend its credits, which the vendor spends only past
			// its own 100%: the user's cap below that holds it first, and
			// they are never reached (zwm_vincent on X)
			spends = fmt.Sprintf(". It is set to spend %s, which are spent only past 100%% of a window, so this cap holds it before any are", spendsText(w.CapSpends))
		}
		if w.CapAmount > 0 {
			s = fmt.Sprintf("%s has used %s %s of a usage window, past its cap of %s", label, amountText(w.CapCount), w.CapUnit, amountText(w.CapAmount))
		}
		if w.SpendCap > 0 || w.BudgetTokens > 0 {
			capText, spentText := usd(w.SpendCap), usd(w.Spent)
			if w.SpendCur == "cny" {
				capText = moneyIn(w.SpendAmount, "cny")
				if w.SpendRate > 0 {
					spentText = moneyIn(w.Spent*w.SpendRate, "cny")
				}
			}
			s = fmt.Sprintf("%s has spent %s of the %s spend cap set on it %s, as MegaPie's usage prices its calls", label, spentText, capText, spendPeriod(w.SpendPeriod, w.SpendSince, now))
			if w.SpendUnread != "" {
				s = fmt.Sprintf("%s's spend cap of %s %s can't be checked, as %s, so the key is held rather than spend past it", label, capText, spendPeriod(w.SpendPeriod, w.SpendSince, now), w.SpendUnread)
			}
			if w.Budget {
				s = budgetReason(w)
			}
		}
		if w.NoCredits {
			s = fmt.Sprintf("%s has used up a usage window and is set not to spend its credits", label)
			if w.ExtraUsage {
				s = fmt.Sprintf("%s has used up a usage window and is set not to spend extra usage", label)
			}
			if w.Wallet {
				s = fmt.Sprintf("%s has used up a usage window, and MegaPie doesn't spend its wallet balance past the plan unless it is let", label)
			}
		}
		if w.Unread != "" {
			s = fmt.Sprintf("%s is held, as %s and its provider is set to check usage near the cap", label, w.Unread)
		}
		if w.CapBack != nil {
			s += ", until " + heldClock(*w.CapBack, now)
			if soonest.IsZero() || w.CapBack.Before(soonest) {
				soonest = *w.CapBack
			}
		}
		held = append(held, s+spends)
	}
	return held, soonest
}

// spendAdvice is how to go on past a key's spend cap.
const spendAdvice = "raise or lift the key's spend cap in MegaPie (Providers → the key's spend cap, or megapie provider spend-cap), or add a fallback"

// spendOnly says whether every one of ws held is held at a key's spend
// cap.
func spendOnly(ws []Weighed) bool {
	n := 0
	for _, w := range ws {
		if w.Capped == 0 {
			continue
		}
		if w.SpendCap == 0 {
			return false
		}
		n++
	}
	return n > 0
}

// capTurnWhy says why an account near its cap is held short of it by
// turn points (Weighed.CapTurn): what a turn there has spent, and what
// turns its reading doesn't have yet are taken to spend (ahead, of turn).
func capTurnWhy(turn, ahead float64) string {
	var why []string
	if own := turn - ahead; own > 0.005 {
		why = append(why, "a turn there has spent up to "+pointsText(own))
	}
	if ahead > 0 {
		why = append(why, "turns its last reading doesn't have yet are taken to spend "+pointsText(ahead))
	}
	return strings.Join(why, ", and ")
}

// pointsText is v points of a usage window.
func pointsText(v float64) string {
	if t := amountText(v); t != "1" {
		return t + " points"
	}
	return "1 point"
}

// amountText is a window's count as a cap at a fixed amount says it: whole
// when it is, else to two places.
func amountText(v float64) string {
	return strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
}

// usd is an amount in dollars as a spend cap is told: cents kept.
func usd(v float64) string {
	return "$" + strconv.FormatFloat(math.Floor(v*100+0.5)/100, 'f', 2, 64)
}

// moneyIn is an amount in cur ("cny" or "usd") as a spend cap is told:
// cents kept.
func moneyIn(v float64, cur string) string {
	sign := "$"
	if cur == "cny" {
		sign = "¥"
	}
	return sign + strconv.FormatFloat(math.Floor(v*100+0.5)/100, 'f', 2, 64)
}

// spendPeriod is the period a spend cap counts over, as a reason tells it.
func spendPeriod(period string, since *time.Time, now time.Time) string {
	switch period {
	case provider.SpendMonth:
		return "for this month"
	case provider.SpendTotal:
		if since == nil || since.IsZero() {
			return "in all"
		}
		return "in all since " + since.In(now.Location()).Format("Jan 2 2006")
	}
	return "for today"
}

// spendsText is what Weighed.CapSpends names, as a reason tells it.
func spendsText(spends string) string {
	if spends == "extra usage" {
		return "its extra usage"
	}
	return "its " + spends
}

// capAdvice is where the caps holding ws are changed: the account's Usage
// cap, or the meter of a window whose own cap holds it, by name when
// one account is held (zwm_vincent on X, with a cap on each window).
func capAdvice(ws []Weighed) string {
	if w := capHeldOne(ws); w != nil && w.CapWindow != "" {
		// the account by the name the reason gives it: one the user named
		// isn't told by its sign-in here either
		who := "<account>"
		if w.Who != "" && w.shown() == w.Who {
			who = shellWord(w.Who)
		}
		where, cmd := "Providers → the account's Usage cap", fmt.Sprintf("megapie provider account-cap %s %s <percent|off>", w.Provider, who)
		if w.CapPace {
			return fmt.Sprintf("turn off Keep pace on that window in MegaPie (Providers → the account's %s meter, or megapie provider account-cap %s %s --window %s no-pace)", strconv.Quote(w.CapWindow), w.Provider, who, shellWord(w.CapWindow))
		}
		if w.CapOwn {
			where = fmt.Sprintf("Providers → the account's %s meter", strconv.Quote(w.CapWindow))
			cmd = fmt.Sprintf("megapie provider account-cap %s %s --window %s <percent|none>", w.Provider, who, shellWord(w.CapWindow))
		}
		return fmt.Sprintf("raise or lift the cap in MegaPie (%s, or %s)", where, cmd)
	}
	return "raise or lift the cap in MegaPie (Providers → the account's cap, or megapie provider account-cap)"
}

// heldAdvice is how to go on now past what heldBy says holds, by what
// ws holds back from being spent: a Codex account's credits, a Claude
// account's extra usage, or both.
func heldAdvice(ws []Weighed) string {
	capped, noCredits := heldBy(ws)
	if !noCredits {
		return capAdvice(ws)
	}
	credits, extra, wallet := heldSpends(ws)
	var let []string
	if wallet {
		let = append(let, "let the account spend its wallet balance past the plan (Usage → the account's Use wallet balance)")
	}
	if credits {
		let = append(let, "if an account holds credits, let it spend them (Usage → the account's Use credits, or megapie quota credits <account> on)")
	}
	if extra {
		let = append(let, "let a Claude account spend extra usage (Providers → Claude → Advanced → Spend extra usage on, or megapie settings set claudeNoExtraUsage off) or lift the cap on its Usage credits")
	}
	if !capped {
		return "to go on now, " + strings.Join(let, ", or ")
	}
	return "to go on now, raise or lift a cap (Providers → the account's cap, or megapie provider account-cap) or " + strings.Join(let, ", or ")
}

// heldSpends says what the accounts of ws held at 100% are held from
// spending: a Codex account's credits, a Claude account's extra usage,
// a plugin account's wallet balance.
func heldSpends(ws []Weighed) (credits, extra, wallet bool) {
	for _, w := range ws {
		if w.Capped > 0 && w.NoCredits {
			credits = credits || !w.ExtraUsage && !w.Wallet
			extra, wallet = extra || w.ExtraUsage, wallet || w.Wallet
		}
	}
	return credits, extra, wallet
}

// notSpent names what heldSpends says ws's accounts don't spend.
func notSpent(ws []Weighed) string {
	credits, extra, wallet := heldSpends(ws)
	var them []string
	if credits {
		them = append(them, "its credits")
	}
	if extra {
		them = append(them, "extra usage")
	}
	if wallet {
		them = append(them, "its wallet balance")
	}
	if len(them) == 0 {
		return "its credits"
	}
	return strings.Join(them, " or ")
}

// heldBy says what holds the accounts of ws held at a share: a usage cap
// set on one, credits it is set not to spend, or both.
func heldBy(ws []Weighed) (capped, noCredits bool) {
	for _, w := range ws {
		if w.Capped > 0 {
			capped, noCredits = capped || !w.NoCredits, noCredits || w.NoCredits
		}
	}
	return capped, noCredits
}

// checkpointCappedRecord is the call's record of checkpointCappedError's
// refusal, told apart as cappedRecord's.
func checkpointCappedRecord(ws []Weighed) string {
	switch capped, noCredits := heldBy(ws); {
	case !noCredits:
		return "native compaction's account at its usage cap"
	case !capped:
		return "native compaction's account held: set not to spend " + notSpent(ws)
	}
	return "native compaction's account held: at its usage cap or set not to spend " + notSpent(ws)
}

// cappedRecord is the call's record of the same refusal as cappedError,
// told apart the same way.
func cappedRecord(ws []Weighed) string {
	if budgetOnly(ws) {
		if spendUnreadOnly(ws) {
			return "every provider at a budget that can't be checked"
		}
		return "every provider at its budget"
	}
	if spendOnly(ws) {
		if spendUnreadOnly(ws) {
			return "every key at a spend cap that can't be checked"
		}
		return "every key at its spend cap"
	}
	if unread(ws) {
		return "every account at its usage cap or its usage unread"
	}
	switch capped, noCredits := heldBy(ws); {
	case !noCredits:
		return "every account at its usage cap"
	case !capped:
		return "every account held: set not to spend " + notSpent(ws)
	}
	return "every account held: at its usage cap or set not to spend " + notSpent(ws)
}

// capHeldOne is the one of ws held at a usage cap the user set on it, a
// share of one of its windows, for the GUI to say why in the reader's own
// words, which window, its use, the cap, and where that cap is changed
// (Route.CapHeld, Call.CapHeld): cappedRecord's "every account at its
// usage cap" said none of it, at 98% of a 99% cap with credits on
// (zwm_vincent on X). nil when none or several are held, or one is held
// for something else: credits it won't spend, a spend cap or budget, an
// amount, usage that can't be read.
func capHeldOne(ws []Weighed) *Weighed {
	var one *Weighed
	for i, w := range ws {
		if w.Capped == 0 {
			continue
		}
		if one != nil || w.NoCredits || w.SpendCap > 0 || w.Budget || w.Unread != "" || w.CapAmount > 0 {
			return nil
		}
		one = &ws[i]
	}
	if one == nil {
		return nil
	}
	w := *one
	return &w
}

// unread says whether one of ws is held as its usage can't be told
// (carefulDoubt).
func unread(ws []Weighed) bool {
	for _, w := range ws {
		if w.Capped > 0 && w.Unread != "" {
			return true
		}
	}
	return false
}

// creditsHeld are those of cs held only as they won't spend their
// credits: out of their allowance at the vendor's own 100%, where one
// that spends its resets by itself spends one (codex_autoreset.go). One
// held at the user's cap never does.
func creditsHeld(cs []candidate) []candidate {
	var out []candidate
	for i := range cs {
		if h := cs[i].capped; h != nil && h.noCredits {
			out = append(out, cs[i:i+1]...)
		}
	}
	return out
}

// capHeldOnly are those of cs held at the usage cap the user set on them,
// not for credits they won't spend: a conversation kept strictly on one
// goes on there past the cap (provider.AffinityStrict, #1797).
func capHeldOnly(cs []candidate) []candidate {
	var out []candidate
	for i := range cs {
		if h := cs[i].capped; h != nil && !h.noCredits && h.spend == nil {
			out = append(out, cs[i:i+1]...)
		}
	}
	return out
}

// barredOf is how the trace tells the accounts or keys the user set not
// to serve the model: left out, as those not listing it are.
func barredOf(cs []candidate, q *provider.Provider, fallback bool, from provider.Protocol) []Weighed {
	var out []Weighed
	for i := range cs {
		c := &cs[i]
		w := weighedAt(c, q, &weighing{}, fallback, from)
		w.Unlisted = true
		if h := c.capped; h != nil {
			w.Capped, w.CapShare = traceCap(h.cap)
			w.Used, w.NoCredits, w.ExtraUsage, w.Wallet, w.Unread, w.CapTurn, w.CapAhead = h.used, h.noCredits, h.extra, h.wallet, h.unread, h.turn, h.ahead
			w.CapAmount, w.CapCount, w.CapUnit = h.amount, h.count, h.unit
			w.CapWindow, w.CapOwn, w.CapSpends, w.CapPace = h.window, h.own, h.spends, h.pace
			if sp := h.spend; sp != nil {
				w.SpendCap, w.Spent, w.SpendPeriod = sp.usd, sp.spent, sp.period
				w.SpendAmount, w.SpendCur, w.SpendRate = sp.amount, sp.cur, sp.rate
				w.Budget, w.SpendUnread, w.SpendFlight = sp.budget, sp.unread, sp.flight
				w.BudgetTokens, w.TokensUsed, w.TokensFlight, w.BudgetCacheReads = sp.tokens, sp.tokensUsed, sp.tokensFlight, sp.cacheReads
				if sp.period == provider.SpendTotal {
					w.SpendSince = &sp.since
				}
			}
			if !h.back.IsZero() {
				w.CapBack = &h.back
			}
		} else {
			w.Barred, w.barredAccount = true, [2]string{c.p.ID, c.p.AccountID()}
		}
		out = append(out, w)
	}
	return out
}

// barredError says why a request for model went nowhere when every account
// or key that could take it was set not to serve it.
func barredError(model string, ws []Weighed) string {
	var names []string
	for _, w := range ws {
		if !slices.Contains(names, w.Name) {
			names = append(names, w.Name)
		}
	}
	return fmt.Sprintf("model %q is set not to be served by any account or key of %s: each one's own list of models leaves it out. To let one serve it, in MegaPie's Providers click the model count on that account's or key's row (such as “2 models”), tick the model and Save, or choose All models; or pick another model", model, strings.Join(names, ", "))
}

// asideOf is how the trace tells the keys made for another protocol than
// those routed over: after them, in the order they suit the request.
func asideOf(cs []candidate, q *provider.Provider, fallback bool, from provider.Protocol) []Weighed {
	var out []Weighed
	for i := range cs {
		w := weighedAt(&cs[i], q, &weighing{}, fallback, from)
		w.Aside = true
		out = append(out, w)
	}
	return out
}

// restLast moves those resting after a recent failure behind the rest,
// and a Codex account set to spend its credits last that has gone onto
// them (creditsLast) behind both, and one known to lack its model
// (lacking) behind all, those in their own order. An account
// signed out (provider.SignedOut) goes behind them all, whatever else it
// is: asked only when nothing else is left (signed_out.go).
func restLast(out []candidate, pl planned) ([]candidate, planned) {
	if len(out) == 1 {
		pl.order[0].Rest = restOn(&out[0]) // tried all the same: there is no other
		pl.order[0].CreditsLast = out[0].creditsLast(time.Now())
		pl.order[0].SignedOut = provider.SignedOut().Out(&out[0].p)
		return out, pl
	}
	now := time.Now()
	signedOut := provider.SignedOut()
	const (
		ready = iota
		rests
		last
		gone
		places
	)
	place := make([]uint8, len(out))
	moved := false
	for i := range out {
		c, w := &out[i], &pl.order[i]
		rest := restOn(c)
		if rest != nil {
			w.Rest = rest
		}
		switch {
		case signedOut.Out(&c.p):
			// its sign-in is gone (signed_out.go): behind everything, kept
			// for when nothing else is left
			w.SignedOut = true
			place[i] = gone
		case c.creditsLast(now):
			w.CreditsLast = true
			place[i] = last
		case rest != nil:
			place[i] = rests
		default:
			place[i] = ready
		}
		moved = moved || i > 0 && place[i] < place[i-1]
	}
	if !moved {
		return out, pl // in this order as they are: nothing copied
	}
	cs, order := make([]candidate, 0, len(out)), make([]Weighed, 0, len(out))
	for at := range uint8(places) {
		for i := range place {
			if place[i] == at {
				cs, order = append(cs, out[i:i+1]...), append(order, pl.order[i:i+1]...)
			}
		}
	}
	pl.order = order
	return cs, pl
}

// restOn is c's rest (resting), nil when it isn't resting: a Rest of
// its own on the heap only then.
//
//go:noinline
func restOn(c *candidate) *Rest {
	r, ok := c.resting()
	if !ok {
		return nil
	}
	kept := r
	return &kept
}

func (c *candidate) resting() (Rest, bool) {
	key := c.restKey()
	if r, ok := restOf(key); ok {
		return r, true
	}
	if id := c.restID(); id != key {
		return restOf(id)
	}
	return Rest{}, false
}

// spentModel says whether every account or key routing would try for
// p's model is out of its allowance as last known: held at its usage cap,
// resting after the vendor said it is out of quota or credit (the
// account's, or its model's own pool), or with a window that counts the
// model used up. back is when the first of them is, zero when none says.
// A model magpie picks for a call of its own (AutoVision, autoSearcher)
// is one routing would still try: a turn's own model goes to the one
// candidate it has all the same, but the describer or searcher picked in
// its place can be another (#1801). Unknown allowance, or a rest for a
// rate limit or an error, is not spent.
func spentModel(p provider.Provider, model string, from provider.Protocol, now time.Time) (back time.Time, spent bool) {
	out, aside, _, barred := perKeyBarred(&p, model, from)
	soonest := func(t time.Time) {
		if !t.IsZero() && (back.IsZero() || t.Before(back)) {
			back = t
		}
	}
	for _, c := range barred {
		if c.capped != nil {
			soonest(c.capped.back)
		}
	}
	for _, c := range append(out, aside...) {
		if r, ok := c.resting(); ok && (r.Why == failQuota || r.Why == failCredit) {
			soonest(r.Until)
			continue
		}
		if t := c.full(now); !t.IsZero() {
			soonest(t)
			continue
		}
		return time.Time{}, false
	}
	return back, true
}

var restingUntil = struct {
	sync.Mutex
	m    map[string]time.Time
	note map[string]Rest // why each rests
	// lifted is when each rest was lifted before its time — by hand
	// (Unrest), or its windows renewed — by the key it rested by: the
	// kept routes still say it rested, and the Routing page reads this
	// (TraceState.Lifted) to stop showing a rest lifted since it was
	// found, from whichever page lifted it (zoecats on Discord: Try now
	// in the provider's editor left Routing at 429 until a restart)
	lifted map[string]time.Time
	// renewAsked is, by the key it rests by, the end of a rest the vendor
	// timed that a reading's renewal had asked again once
	// (askOnRenewalLocked): not asked so again till another time is named
	renewAsked map[string]time.Time
}{m: map[string]time.Time{}, note: map[string]Rest{}, lifted: map[string]time.Time{}}

// liftedLocked notes that the rest by key was lifted now, with
// restingUntil held. A lift older than any rest can be is let go.
func liftedLocked(key string, now time.Time) {
	for k, at := range restingUntil.lifted {
		if now.Sub(at) > provider.MaxMonthlyReset {
			delete(restingUntil.lifted, k)
		}
	}
	restingUntil.lifted[key] = now
	// the limit it was shown for is over too (limit_notice.go): written
	// by saveDropped once the lock is let go
	if dropNotice(key) {
		noticesDropped.Store(true)
	}
}

// liftedRests is when each rest lifted before its time was lifted, by
// the key it rested by.
func liftedRests() map[string]time.Time {
	restingUntil.Lock()
	defer restingUntil.Unlock()
	if len(restingUntil.lifted) == 0 {
		return nil
	}
	out := make(map[string]time.Time, len(restingUntil.lifted))
	for k, at := range restingUntil.lifted {
		out[k] = at
	}
	return out
}

// restOf is why a candidate is resting, while it is.
func restOf(id string) (Rest, bool) {
	restingUntil.Lock()
	defer restingUntil.Unlock()
	until := restingUntil.m[id]
	if !time.Now().Before(until) {
		return Rest{}, false
	}
	r := restingUntil.note[id]
	r.Until = until
	return r, true
}

// quotaWords are how vendors say "out of quota" or "slow down" when their
// status code doesn't: some answer 400 or 403 with it. AStudio's spent
// points (pointsSpent) too. provider.QuotaWords owns them: a model test
// doesn't read a refusal that says them as the key's lack of the model.
var quotaWords = provider.QuotaWords

// quotaSaid is whether an error's words, with no status to go by, say
// out of quota or slow down: quotaWords, unless they say the conversation
// is too long for the model, whose "context_length_exceeded" or "exceeds
// the maximum" holds quotaWords' "exceeded" (#1944).
func quotaSaid(msg string) bool {
	return quotaWords.MatchString(msg) && !tooLong(http.StatusBadRequest, msg) && !strings.Contains(msg, claudeTUIErrLead)
}

// unservedWords are how a vendor says the model isn't one it serves this
// key, or this way — words another provider, or key, may not answer with.
// provider.ModelUnserved owns them: a plugin's 401 that says them doesn't
// mark the account's sign-in either.
var unservedWords = provider.ModelUnserved

// modelRefused says the vendor turned the request away over its model
// alone — not one this key's plan, or this key, may use: SenseNova's 403
// "model is not available in the current token plan" for
// deepseek-v4.1-flash, while the same key serves deepseek-v4-flash
// (#1235). The key or account isn't at fault, so only its model rests,
// and its other models are asked as before. A refusal that also says
// quota, credit or a rate limit is about the account, and rests it.
func modelRefused(status int, body []byte) bool {
	return readError(body).modelRefused(status)
}

func (e errorText) modelRefused(status int) bool {
	if status >= 500 {
		// a relay pooling accounts says why each refused it in the last
		// one's words (poolLastError): when those are the model's, the
		// model is what the relay can't serve, not the key
		if m := poolLastError.FindSubmatch(e.words); m != nil {
			return modelRefused(http.StatusNotFound, m[1])
		}
		return false
	}
	if e.modelRetired(status) {
		return true
	}
	switch status {
	case 400, 403, 404, 422:
	default:
		return false
	}
	// the words are matched decoded, too (#1669)
	body := e.words
	return unservedWords.Match(body) && !quotaWords.Match(body) && !refusedWords.Match(body) && !zdrRefused(status, body) && !retentionRefused(status, body)
}

// poolLastError is a relay that pools accounts (CLIProxyAPI) answering,
// once every account it has for the model refused, its 503
// "auth_unavailable: no auth available (providers=codex, model=gpt-6-sol;
// last upstream error: model_not_found: The 'gpt-6-sol' model is not
// supported when using Codex with a ChatGPT account.)" (Jray05343207 on
// X): its accounts are ChatGPT plans that lack the model, which the relay
// lists all the same. Read as the 503 it came with, it rested the whole
// key as an outage, with every model on it, and another provider of the
// model was never asked for it. The words after "last upstream error:"
// are the refusal itself.
var poolLastError = lazyre.New(`(?i)no auth available \(providers=[^;)"]*; last upstream error: ([^"\n]+)`)

// retiredWords are how a vendor says the model is retired, though its
// list may still name it: OpenCode Zen's 410 {"type":"error","error":
// {"type":"ModelDeprecated","message":"Model exo-free has been
// deprecated."}} (MOMO on Discord), OpenAI's "The model … has been
// deprecated".
var retiredWords = lazyre.New(`(?i)model.{0,80}(has been|was|is now|is) (deprecated|retired|discontinued|decommissioned|sunset)`)

// modelRetired identifies a retired catalog entry on this provider.
func (e errorText) modelRetired(status int) bool {
	switch status {
	case 400, 404, 410, 422:
	case 401:
		// OpenCode Zen's word for a model it serves no more, said with
		// its sign-in status: the key is good (a bad one is AuthError)
		return zenModelGone.Match(e.body)
	default:
		return false
	}
	// the safety filter turning the request away (#3274) is about the
	// request, whatever its message says of the model
	if _, refused := policyRefusal(e.body); refused {
		return false
	}
	// the words are matched decoded, too (#1669)
	if quotaWords.Match(e.words) {
		return false
	}
	// OpenCode Go's 400 for a model its plan doesn't include ("Model
	// hy4-flash-free isn't included in OpenCode Go", plugins#1818) is
	// about the model alone, as its 410 for one deprecated is
	return retiredCode.Match(e.words) || retiredWords.Match(e.words) || provider.OpenCodeNotIncluded(string(e.words))
}

// retiredCode is a vendor's code for it, said of the model asked for.
var retiredCode = lazyre.New(`(?i)"ModelDeprecated"|\bmodel_(deprecated|retired)\b`)

// retiredItself is modelRetired for a speech model, which has no other to
// rest beside it: the refusal is of model by name, or by a code that is
// about the one asked. A 404 that says neither may be a wrong address, or
// a key with no access to the model (OpenAI's "does not exist or you do not
// have access to it").
func retiredItself(status int, body []byte, model string) bool {
	e := readError(body)
	if !e.modelRetired(status) {
		return false
	}
	said := e.words
	return retiredCode.Match(said) || bytes.Contains(bytes.ToLower(said), bytes.ToLower([]byte(model)))
}

// zenModelGone is OpenCode Zen's 401 for a model it no longer serves,
// as it answered glm-5-free and kimi-k2.5-free on 2026-10-10 once they
// left its free list: {"type":"error","error":{"type":"ModelError",
// "message":"Model glm-5-free is not supported"}}. Read in the vendor's
// body, or in the message magpie put it into ("OpenCode Zen Free: Model
// glm-5-free is not supported"). Not its "is not supported for format
// anthropic", a model served on another API (wrongEndpoint), and not its
// AuthError "Invalid API key." for a key it doesn't take.
var zenModelGone = lazyre.New(`(^|[\s:"])Model [^"\s]+ is not supported("|\s*$)`)

// refusedWords are how a vendor says it won't take requests from this
// client at all — WorkBuddy's "Illegal API invocation from an unapproved
// channel" to a chat opening with another agent's own system prompt — a
// refusal of the provider, not of the request, another member may serve.
// The AutoClaw plugin's 406 says it in its own words: "AutoClaw refuses
// chats whose system prompt carries another agent's identity line …, so an
// unknown one needs another provider in this group". Read as anything
// else, the group stopped at AutoClaw, and its six other members, which
// take the same prompt, were never asked (plugins#1094: ZCode's subagent
// line).
var refusedWords = lazyre.New(`(?i)unapproved channel|illegal api invocation|system prompt carries another agent's identity line`)

// promptRefused says a vendor answered with that refusal: the agent's
// prompt, not the account, is at fault. The prompt a relay echoes in its
// error is no such answer (provider.Unechoed, #10873).
func promptRefused(status int, body []byte) bool {
	return status >= 400 && refusedWords.Match(provider.Unechoed(body))
}

// regionWords are how a vendor says it doesn't serve where the request
// comes from: Google's 400 FAILED_PRECONDITION "User location is not
// supported for the API use." (Gemini, Antigravity, Code Assist; #1621),
// and OpenAI's "unsupported_country_region_territory", which a relay may
// pass on as a 400. It is about the address the request leaves from, not
// the request, the model or the account: another member, going another
// way, may answer, and none rests for it (restAfterMarked, #5182). Google
// decides it per connection, so the connection it came on is not used
// again (regionFresh).
// A request's own field named location ("location field is not
// supported") isn't one.
var regionWords = lazyre.New(`(?i)\buser location is not supported for the api use\b|unsupported_country_region_territory|country, region,? or territory not supported`)

// regionRefused says the vendor refused the request for where it came
// from, with regionWords.
func regionRefused(status int, body []byte) bool {
	return status >= 400 && regionWords.Match(body)
}

// zdrCoded is Command Code's error code for a model no Zero Data
// Retention upstream serves, as the error's code or type, asked with
// x-cmd-zdr: 1 (its plugin's switch, magpie-community/plugins#246): the
// Provider API's 422 {"error":{"message":"This model has no
// zero-data-retention upstream. Remove the x-cmd-zdr header or choose a
// different model.","type":"invalid_request_error","code":
// "cmd_zdr_no_providers"}}, and the 400 the plugin makes of Go's error
// line, {"error":{…,"type":"cmd_zdr_no_providers","code":400}}. Matched
// where the error names its code, not in its words: "…a different
// model.","type":"invalid_request_error" reads as a model unserved
// (unservedWords) otherwise.
var zdrCoded = lazyre.New(`\\?"(type|code)\\?"\s*:\s*\\?"cmd_zdr_no_providers\\?"`)

// zdrRefused says Command Code turned the request away for its Zero Data
// Retention setting: a choice the user made for every request to the
// provider, not the model or the account failing. Nothing rests for it,
// so the model answers again as soon as the switch is off; the same
// model at the same provider, sent the same header, isn't asked again;
// another member may be.
func zdrRefused(status int, body []byte) bool {
	return (status == 400 || status == 422) && zdrCoded.Match(body)
}

// retentionWords are Bedrock's 400 ValidationException for a model whose
// maker requires human review (provider.NeedsAWSReview), asked from an
// account whose data retention mode allows none: "data retention mode
// 'default' is not available for this model". Bedrock Mantle's words for
// the same are "This model is not available under data retention mode
// 'default'."
var retentionWords = lazyre.New(`(?i)data retention mode \S{1,40} is not available for this model|model is not available under data retention mode '`)

// retentionRefused says Bedrock turned the request away for the account's
// data retention mode, set in AWS for each Region (aws_review, or the
// legacy provider_data_share, serves these models). The key and its other
// models are as good as they were and this one answers as soon as the
// mode is set, so nothing rests; the agent has AWS's words, and in a
// group the next member is asked.
func retentionRefused(status int, words []byte) bool {
	return status == http.StatusBadRequest && retentionWords.Match(words)
}

func legalRefused(status int, words []byte) bool {
	return status == http.StatusUnavailableForLegalReasons && !regionRefused(status, words)
}

// windowOf is the tokens a provider's model takes, where known: the
// user's for the model, else its catalog entry's (Provider.WindowOf, where
// the one set for all the provider's models is no larger than the model's
// own, #2112), else the one set for all of them.
func windowOf(p provider.Provider, model string) int {
	return windowIn(provider.ServedModels, p, model)
}

// windowIn is windowOf with the catalog read from served, for a caller
// that weighs several models to read it once.
func windowIn(served func() *provider.ModelIndex, p provider.Provider, model string) int {
	if n := p.Contexts[model]; n > 0 {
		return n
	}
	for e := range served().Named(p.ID, model) {
		if e.Context > 0 {
			return e.Context
		}
	}
	return p.ContextOf(model)
}

// roomIn is the most tokens a provider's model takes before it refuses a
// request as too long, which roomy and holds weigh a request by:
// windowIn's, and for a ChatGPT account the max_context_window its list
// gives above that (Entry.MaxContext), unless the user set a window for
// the model themselves. Codex holds a conversation to context_window
// (gpt-6.2-sol's 500K) unless its model_context_window is raised, up to
// max_context_window (872K; codex-rs models-manager's
// with_config_overrides), and the backend takes a request that long
// (kdajenks on X: a Pro and a Plus account were passed over for a
// request past 500K, "longer than its 500K window", which either takes).
// Every other provider's is windowIn's: a Copilot model's MaxContext is
// a long tier priced above its window.
func roomIn(served func() *provider.ModelIndex, p provider.Provider, model string) int {
	w := windowIn(served, p, model)
	if p.Account == nil || p.Account.Agent != "codex" || p.Contexts[model] > 0 {
		return w
	}
	for e := range served().Named(p.ID, model) {
		if e.WindowSet {
			return w
		}
		return max(w, e.MaxContext)
	}
	return w
}

func roomy(cs []candidate, pl planned, from provider.Protocol, body []byte) (out []candidate, _ planned, smallW []Weighed) {
	if len(cs) < 2 {
		return cs, pl, nil
	}
	served := lazy.Value(provider.ServedModels) // the catalog, read once
	least, windows := 0, map[string]int{}
	key := func(c *candidate) string { return c.p.ID + "\x00" + c.model }
	for i := range cs {
		c := &cs[i]
		if _, ok := windows[key(c)]; ok {
			continue
		}
		w := roomIn(served, c.p, c.model)
		windows[key(c)] = w
		if w > 0 && (least == 0 || w < least) {
			least = w
		}
	}
	// one model has nothing to choose between, and a body shorter than
	// the least window can't estimate past it: neither is parsed
	if len(windows) < 2 || least == 0 || len(body)/4 < least {
		return cs, pl, nil
	}
	f := parsedOf(from, body, false, true)
	if !f.ok {
		return cs, pl, nil
	}
	tokens := f.tokens
	var order []Weighed
	parallel := len(pl.order) == len(cs)
	for i := range cs {
		if w := windows[key(&cs[i])]; w > 0 && tokens >= w {
			if parallel {
				smallW = append(smallW, pl.order[i:i+1]...)
				smallW[len(smallW)-1].Window = w
			}
			continue
		}
		out = append(out, cs[i:i+1]...)
		if parallel {
			order = append(order, pl.order[i:i+1]...)
		}
	}
	if len(out) == 0 || len(out) == len(cs) {
		return cs, pl, nil
	}
	if parallel {
		pl.order = order
	}
	return out, pl, smallW
}

type holdWriter struct {
	w          http.ResponseWriter
	header     http.Header
	status     int
	passing    bool
	checkQuota bool
	quota      *provider.QuotaExhaustion
	held       bytes.Buffer
	retired    bool

	failMsg                        string
	refused, refusedAfter, errored bool
	after                          []byte
	ended                          bool
	tail                           [holdTail]byte
	tailN                          int

	ctx          context.Context
	proto        provider.Protocol
	first        firstToken
	stop         func()
	streams      bool
	heard, wrote time.Time
	atLine       bool
	mu           sync.Mutex
	stuck, name  string

	upstreamKeys []string
	there        RemoteRoute
	tierStamp    func(http.Header)
	kept         []func()
}

func (h *holdWriter) onceKept(f func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.kept = append(h.kept, f)
}

func newHoldWriter(w http.ResponseWriter) *holdWriter {
	return &holdWriter{w: w, header: http.Header{}, first: firstToken{start: time.Now()}}
}

func (h *holdWriter) Header() http.Header { return h.header }

func (h *holdWriter) note(k, v string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.header.Set(k, v)
}

// unnote takes back a header note set, for a value no longer known.
func (h *holdWriter) unnote(k string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.header.Del(k)
}

func (h *holdWriter) WriteHeader(code int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.writeHeader(code)
}

func (h *holdWriter) writeHeader(code int) {
	if h.status != 0 {
		return
	}
	h.status = code
	if h.tierStamp != nil {
		h.tierStamp(h.header)
	}
	if h.quota != nil && code == http.StatusTooManyRequests {
		return
	}
	h.pass()
}

func (h *holdWriter) pass() {
	dst := h.w.Header()
	for k, v := range h.header {
		switch k {
		case resetsHeader, refusedHeader, namedStatusHeader, askedTwiceHeader,
			zdrHeader, shapeToldHeader, answeredThereHeader, keyLimitThereHeader:
			continue
		}
		dst[k] = v
	}
	h.w.WriteHeader(h.status)
	h.passing, h.wrote, h.atLine = true, time.Now(), true
	h.heard = h.wrote
}

func (h *holdWriter) Write(b []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stuck != "" {
		return 0, errors.New(h.stuck)
	}
	if h.status == 0 {
		h.writeHeader(http.StatusOK)
	}
	if !h.passing {
		return h.held.Write(b)
	}
	for _, f := range h.kept {
		f()
	}
	h.kept = nil
	h.heard = time.Now()
	h.sent(b)
	if word := streamWordOf(b); word.b != nil {
		h.seeWord(word)
		h.first.seeWord(word)
		h.refusalAfterWord(word)
		if ww, ok := h.w.(wordWriter); ok {
			return ww.writeWord(word)
		}
	} else {
		h.see(b)
		h.first.see(b)
		h.refusalAfter(b)
	}
	return h.w.Write(b)
}

// streamEnds are how each protocol's stream says it is over, in every
// spelling a relay sends: SSE makes the space after "data:" and "event:"
// optional, and JSON the one after a colon (data:[DONE] from a relay was
// logged 499 when the agent hung up on it, #1978). A JSON marker can only
// appear outside a quoted string, as text that says so is escaped; an SSE
// one starts a line, which text inside the JSON can't.
var streamEnds = [][]byte{
	[]byte(`"type":"response.completed"`), []byte(`"type": "response.completed"`), // Responses
	[]byte(`"type":"response.incomplete"`), []byte(`"type": "response.incomplete"`),
	[]byte(`"type":"message_stop"`), []byte(`"type": "message_stop"`), // Anthropic
	[]byte("\nevent: message_stop"), []byte("\nevent:message_stop"),
	[]byte("\ndata: [DONE]"), []byte("\ndata:[DONE]"), // Chat Completions
}

// holdTail is how much of a stream's last write see reads the next after:
// longer than any of streamEnds.
const holdTail = 32

// see notes a stream's last event going by. An agent may hang up as soon as
// it has that — Codex does — and a reply it had whole is not canceled.
func (h *holdWriter) see(b []byte) {
	if h.ended || h.ctx != nil && h.ctx.Err() != nil {
		return
	}
	// tail and write are read joined; an event's write fits on the stack
	var stack [1024]byte
	buf := stack[:0]
	if h.tailN == 0 {
		buf = append(buf, '\n') // the stream starts a line
	}
	buf = append(buf, h.tail[:h.tailN]...)
	if len(buf)+len(b) <= len(stack) {
		buf = append(buf, b...)
		if streamEnded(buf) {
			h.ended = true
			return
		}
		h.tailN = copy(h.tail[:], buf[len(buf)-min(len(buf), holdTail):])
		return
	}
	// a longer write is read where it is, and joined to the tail only as
	// far as an end begun in the tail reaches: it was copied whole with
	// the tail into a buffer of its size
	if streamEnded(append(buf, b[:holdTail]...)) || streamEnded(b) {
		h.ended = true
		return
	}
	h.tailN = copy(h.tail[:], b[len(b)-holdTail:])
}

// streamEnded is whether b holds one of streamEnds. Each of them starts
// at a quote or a line's start, so b is read once from each quote and
// from each newline, not searched ten times: "type" is in every event,
// and each search for a quoted marker stopped at every quote (~5% of a
// Chat stream's CPU, BenchmarkScratchLongStream).
func streamEnded(b []byte) bool {
	for i := 0; ; i++ {
		j := bytes.IndexByte(b[i:], '"')
		if j < 0 {
			break
		}
		i += j
		v, ok := bytes.CutPrefix(b[i:], []byte(`"type":`))
		if !ok {
			continue
		}
		v, _ = bytes.CutPrefix(v, []byte(" "))
		if bytes.HasPrefix(v, []byte(`"response.completed"`)) || bytes.HasPrefix(v, []byte(`"response.incomplete"`)) ||
			bytes.HasPrefix(v, []byte(`"message_stop"`)) {
			return true
		}
	}
	for i := 0; ; i++ {
		j := bytes.IndexByte(b[i:], '\n')
		if j < 0 {
			return false
		}
		i += j
		if v, ok := bytes.CutPrefix(b[i:], []byte("\nevent:")); ok {
			v, _ = bytes.CutPrefix(v, []byte(" "))
			if bytes.HasPrefix(v, []byte("message_stop")) {
				return true
			}
		} else if v, ok := bytes.CutPrefix(b[i:], []byte("\ndata:")); ok {
			v, _ = bytes.CutPrefix(v, []byte(" "))
			if bytes.HasPrefix(v, []byte("[DONE]")) {
				return true
			}
		}
	}
}

const maxPendingEvent = 1 << 20

// sent notes b going to the agent.
func (h *holdWriter) sent(b []byte) {
	if len(b) > 0 {
		h.wrote, h.atLine = time.Now(), b[len(b)-1] == '\n'
	}
}

// refusalAfter reads the events of a reply that has begun, for the safety
// filter's refusal in one of them. The reply goes through as it comes, so
// the scan that reads a stream held for its first content never sees an
// event that comes after it, and the filter refusing a turn it had begun
// is no failure of the account, as one it refuses before any of it is said
// is not (#248).
func (h *holdWriter) refusalAfter(b []byte) {
	// Every write is read, not only one that looks like a refusal: an
	// event's name may come in one write and its data in the next (#2400).
	// Only an unfinished event's bytes are kept.
	buf := b
	if len(h.after) > 0 {
		h.after = append(h.after, b...)
		buf = h.after
	}
	gone := 0 // how much of buf whole events have taken
	for {
		end := eventEnd(buf[gone:])
		if end < 0 {
			break
		}
		ev := buf[gone : gone+end]
		gone += end
		if mayRefuse(ev) {
			if kind, _, note := streamEvent(ev); kind == eventRefusal || kind == eventRefusalError {
				h.refusedAfter = true
				h.failMsg = note
				if kind == eventRefusalError {
					h.toldError()
				}
			} else if kind == eventError {
				h.toldError()
			}
		}
	}
	buf = buf[gone:]
	if len(buf) == 0 || len(buf) > maxPendingEvent {
		h.after = nil
		return
	}
	h.after = append([]byte(nil), buf...)
}

// toldError notes the stream's own error going by. It ends the reply as
// its last event does (see): an agent hangs up on reading one — pi-ai, so
// DeepSeek Harness and OpenClaw, throws there — and the call was booked as
// the agent's cancel, the vendor's error nowhere (cxzlw on Discord:
// OpenRouter's DeepSeek, its rows all 499). An agent gone before it was
// told nothing, nor is one whose try is still held: that one is told once
// the stream is let through (flow), and never when the try fails.
func (h *holdWriter) toldError() {
	h.errored = true
	if h.passing && (h.ctx == nil || h.ctx.Err() == nil) {
		h.ended = true
	}
}

// mayRefuse is whether an event may be the safety filter's refusal, by the
// words its shapes carry, before it is read as JSON at all: every event of
// a reply that has begun goes through this.
func mayRefuse(ev []byte) bool {
	for _, w := range refusalSays {
		if bodyHasBytes(ev, w) {
			return true
		}
	}
	return false
}

// refusalSays are the words the events a vendor's filter refuses a reply
// with carry: an error's code, or its event's name (event: error, with
// only a message for data), a stop reason's, a finish reason's, a Gemini
// block reason's.
var refusalSays = [][]byte{
	[]byte(`error`), []byte(`failed`), []byte(`refusal`), []byte(`filter`),
	[]byte(`incomplete`), []byte(`finishReason`), []byte(`blockReason`),
	[]byte(`"sensitive"`), // Zhipu's finish_reason
}

func (h *holdWriter) Flush() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.flush()
}

func (h *holdWriter) flush() {
	if f, ok := h.w.(http.Flusher); ok && h.passing {
		f.Flush()
	}
}

// release sends the reply when the gateway has finished inspecting it.
func (h *holdWriter) release() {
	if h.passing || h.status == 0 {
		return
	}
	h.pass()
	h.w.Write(h.held.Bytes())
	h.flush()
}

// watchEvery is how often watch looks at a try.
var watchEvery = time.Second

func onceIn(wait time.Duration, f func(done <-chan struct{})) (end func()) {
	done, over := make(chan struct{}), make(chan struct{})
	t := time.AfterFunc(wait, func() {
		defer close(over)
		f(done)
	})
	return func() {
		close(done)
		if !t.Stop() { // begun: Stop says true only to one that never will be
			<-over
		}
	}
}

func (h *holdWriter) watch() func() {
	if !h.streams {
		return func() {}
	}
	return onceIn(watchEvery, func(done <-chan struct{}) {
		tick := time.NewTicker(watchEvery)
		defer tick.Stop()
		for {
			h.mu.Lock()
			h.keepAlive()
			h.mu.Unlock()
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
	})
}

func (h *holdWriter) keepAlive() {
	if !h.passing || h.ended || h.proto == "" || h.proto == provider.Gemini || h.ctx != nil && h.ctx.Err() != nil {
		return
	}
	if !strings.HasPrefix(h.w.Header().Get("Content-Type"), "text/event-stream") {
		return
	}
	if quiet := time.Since(h.heard); quiet >= translatedQuietLongest {
		h.endStuck(quiet)
		return
	}
	if !h.atLine || time.Since(h.wrote) < keepaliveEvery {
		return
	}
	_, _ = io.WriteString(h.w, ": keepalive\n")
	h.wrote = time.Now()
	h.flush()
}

// endStuck ends an open SSE stream with a single error event.
func (h *holdWriter) endStuck(quiet time.Duration) {
	name := h.name
	if name == "" {
		name = "the provider"
	}
	d := quiet.Round(time.Second)
	if d == 0 {
		d = quiet.Round(time.Millisecond)
	}
	h.stuck = fmt.Sprintf("%s sent nothing for %s; the request was ended", name, d)
	if h.atLine {
		io.WriteString(h.w, "\n")
	} else {
		io.WriteString(h.w, "\n\n")
	}
	streamError(h.w, h.proto, "", http.StatusGatewayTimeout, h.stuck)
	h.ended = true
	h.flush()
	if h.stop != nil {
		h.stop()
	}
}

// incompleteReply opens what a reply wanted whole that ended incomplete
// failed with (endedIncomplete).
const incompleteReply = "the reply ended incomplete"

// eventEnd is where the first whole event in b ends, or -1.
func eventEnd(b []byte) int { return eventEndFrom(b, 0) }

// eventEndFrom is eventEnd with b's first from bytes known to end no event
// (eventUnended).
func eventEndFrom(b []byte, from int) int {
	for i := from; i < len(b); i++ {
		n := bytes.IndexByte(b[i:], '\n')
		if n < 0 {
			return -1
		}
		i += n
		switch rest := b[i+1:]; {
		case len(rest) > 0 && rest[0] == '\n':
			return i + 2
		case len(rest) > 1 && rest[0] == '\r' && rest[1] == '\n':
			return i + 3
		}
	}
	return -1
}

// eventUnended is how much of b, which holds no whole event, needn't be
// looked through again once more comes after it: all but its last two
// bytes, which may be a blank line begun.
func eventUnended(b []byte) int { return max(0, len(b)-2) }

const (
	eventContent = iota
	eventLead    // what comes before a reply's content: a start, a ping
	eventError
	eventRefusal      // the reply's end, by the vendor's safety filter
	eventRefusalError // the filter's error event: canceled like eventError
	eventBuffering    // a lead saying the reply is held back for safety checks
	eventThinking     // reasoning, before anything is said: a refusal may yet end it
	// eventEmptyEnd is a reply's end as it ends a whole turn — a stop,
	// not a cut at its length nor a filter's — in an event that says
	// nothing itself, reasoning at most. The hold reads one only before
	// anything was said (scan): such a reply answered nothing (#6712,
	// #7446)
	eventEmptyEnd
	// eventBlank is text that says nothing: a lone space or newline, as a
	// relay's reply can begin with before it fails in its stream
	// (aixjjxjfjffj on X). Held as a reply's frames are, so an error after
	// it still fails the try and the next one is asked; it has said
	// something all the same, so a reply that ends after it is no empty
	// one (scan)
	eventBlank
)

// endsEmptyChat, endsEmptyAnthropic and endsEmptyGemini tell whether a
// stop reason ends a turn a reply had nothing in (eventEmptyEnd): not one
// cut at its length (answersNothing) nor one a filter or an error ended,
// which say why themselves.
func endsEmptyChat(fin string) bool {
	_, filtered := filterReasons[fin]
	return fin != "" && fin != "length" && fin != "error" && !filtered
}

func endsEmptyAnthropic(stop string) bool {
	switch stop {
	case "end_turn", "stop_sequence", "tool_use":
		return true
	}
	return false
}

func endsEmptyGemini(fin string) bool {
	return fin == "STOP"
}

// refusedStatus is what a refusal with nothing said is answered as: a
// request the agent is told not to send again as it is, rather than a
// reply that looks whole but empty, which Codex asks for again and again,
// each time paying for the prompt (#248).
const refusedStatus = http.StatusBadRequest

// filterReasons are how a vendor says its safety filter stopped the reply:
// Anthropic's stop_reason, OpenAI's finish_reason and incomplete reason,
// an OpenAI or Azure error's code, Factory's error code, and Gemini's
// finishReason and blockReason.
var filterReasons = map[string]string{
	"refusal":                  "refusal",
	"safeguards":               "safeguards",
	"content_filter":           "content_filter",
	"content-filter":           "content_filter",
	"content_policy_violation": "content_filter",
	// OpenAI's images API's code when its moderation refuses a prompt or
	// an image: "Your request was rejected by the safety system" (#11111)
	"moderation_blocked": "moderation_blocked",
	// Factory's usage policy check, a 403 whose code droid 0.245.0 tells
	// apart from an account's 403 the same way (the Factory plugin keeps
	// the code on the error it hands magpie): handed on as its 403, the
	// agent took it for a failed sign-in (sweanng on Discord, ZCode:
	// "Provider authentication failed", reason=auth_failed status=403)
	"content_policy_rejected": "content_policy_rejected",
	// InternLM's content safety filter code and error type:
	// {"type":"content_check_error","code":"content_check_rejected"}
	"content_check_rejected": "content_filter",
	"content_check_error":    "content_filter",
	// StepFun's error type, its filter refusing with an HTTP 451 (#5089):
	// read from the error object, the refusal is the request's, and the
	// group's next member is asked rather than the 451 handed on
	"censorship_blocked": "censorship_blocked",
	// Zhipu's finish_reason when its filter stops GLM's reply, and
	// DashScope's error code when Alibaba's stops Qwen's: both after the
	// reasoning went to the agent, which had it end there (yhwangl on X)
	"sensitive":              "sensitive",
	"data_inspection_failed": "data_inspection_failed",
	"DataInspectionFailed":   "data_inspection_failed",
	"SAFETY":                 "safety",
	"PROHIBITED_CONTENT":     "safety",
	"BLOCKLIST":              "safety",
	"SPII":                   "safety",
	"IMAGE_SAFETY":           "safety",
}

// finishFailed is what a 200 stream the vendor ends with finish_reason
// "error" (#2471) says of itself, in the failure the hold keeps: the turn
// failed, as the word says, and the group's next member answers it, while
// taken for content it reached the agent and the try stood as a success.
const finishFailed = `the reply ended with finish_reason "error"`

// emptyCompleted is what a 200 Responses stream the vendor ends with a
// response.completed that named its output empty and its usage zero
// (#2471, MurmuredVelpro) says of itself, in the failure the hold keeps:
// the turn was answered with nothing, as a translated reply that said
// nothing and counted nothing is (repliesCounted, #2086), and the
// group's next member answers it, while taken for a reply's end it
// reached the agent as a completed turn and the try stood as a success.
// One that counted a token stays a reply, as Claude's own empty end_turn
// does; one that names neither field is taken as it came, a relay's
// completed carrying neither — the fields said are what is read.
const emptyCompleted = `the reply completed with nothing in it and counted no tokens`

// outputEmpty tells whether a Responses reply named its output as carrying
// nothing: an empty list, or null — the field said, not left out.
func outputEmpty(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return string(raw) == "null" || string(raw) == "[]"
}

// outputSays tells whether a reply has text, a call or a compaction:
// an upstream may give an item in its last event alone, and that reply is
// no empty one (giveListed).
func outputSays(raw json.RawMessage) bool {
	var items []streamPart
	if json.Unmarshal(raw, &items) != nil {
		return false
	}
	return slices.ContainsFunc(items, func(p streamPart) bool { return p.Type != "reasoning" && p.said() })
}

func (h *holdWriter) refusalNote(u *Usage) string {
	if u.refusal != "" {
		return u.refusal
	}
	stop := u.Stop
	if h.refused || h.refusedAfter {
		return h.failMsg
	}
	switch stop {
	case "refusal", "filter", "content_filter":
		return refusedDetail(stop, nil)
	}
	return h.header.Get(refusedHeader)
}

// refusedNote is what a refusal is noted as: the vendor's own reason.
func refusedNote(reason string) string {
	return "safety filter: " + reason
}

// refusedDetail is a refusal's note with what Anthropic's classifier said
// of it in stop_details, when it said anything (#1768: which of cyber,
// bio, frontier_llm… it was, for a user to tell one refusal from
// another): its category as given, unknown ones too, and its
// explanation, the vendor's own words, kept to a line. None is made up
// when it gave none.
func refusedDetail(reason string, details json.RawMessage) string {
	var d struct {
		Category    *string `json:"category"`
		Explanation *string `json:"explanation"`
	}
	note := refusedNote(reason)
	if len(details) == 0 || json.Unmarshal(details, &d) != nil {
		return note
	}
	var said []string
	if d.Category != nil && strings.TrimSpace(*d.Category) != "" {
		said = append(said, "category "+strings.TrimSpace(*d.Category))
	}
	if d.Explanation != nil && strings.TrimSpace(*d.Explanation) != "" {
		e := strings.Join(strings.Fields(*d.Explanation), " ")
		if r := []rune(e); len(r) > 200 {
			e = string(r[:200]) + "…"
		}
		said = append(said, e)
	}
	if len(said) == 0 {
		return note
	}
	return note + " (" + strings.Join(said, ": ") + ")"
}

// streamPart is what one event of a reply carries of its content, in any
// protocol, to tell a reply begun from its empty frame (#248).
type streamPart struct {
	Encrypted string `json:"encrypted_content"`
	Type      string `json:"type"`
	Text      string `json:"text"`
	Think     string `json:"thinking"`
	// a Responses item's
	Content []struct {
		Text    string `json:"text"`
		Refusal string `json:"refusal"`
	} `json:"content"`
	Summary []struct {
		Text string `json:"text"`
	} `json:"summary"`
}

// thought tells whether a part is reasoning, said or not yet: a thinking
// block, a reasoning item or its summary. It says nothing to the reader.
func (p streamPart) thought() bool {
	switch p.Type {
	case "thinking", "redacted_thinking", "summary_text", "reasoning_text", "reasoning":
		return true
	}
	return false
}

// said tells whether a part says anything an agent would show or act on:
// text, reasoning, a call. Of what isn't known, a call or a tool's part
// (web_search_call, mcp_tool_use, server_tool_use, ...) says something;
// anything else only frames the reply until something does (#1418).
func (p streamPart) said() bool {
	if p.Encrypted != "" && slices.Contains(compactionKinds, p.Type) {
		return true
	}
	switch p.Type {
	case "text", "output_text", "summary_text", "reasoning_text":
		return p.Text != ""
	case "thinking":
		return p.Think != ""
	case "redacted_thinking":
		return false
	case "message":
		for _, c := range p.Content {
			if c.Text != "" || c.Refusal != "" {
				return true
			}
		}
		return false
	case "reasoning":
		for _, c := range p.Summary {
			if c.Text != "" {
				return true
			}
		}
		for _, c := range p.Content {
			if c.Text != "" {
				return true
			}
		}
		return false
	}
	return strings.Contains(p.Type, "call") || strings.Contains(p.Type, "tool") || strings.HasPrefix(p.Type, "mcp_")
}

// blankText is text that is there and says nothing: spaces, newlines.
func blankText(s string) bool { return s != "" && strings.TrimSpace(s) == "" }

// blank tells whether a part's text, all it says, is blank (blankText): a
// text block or output_text part, or a message item of nothing else.
func (p streamPart) blank() bool {
	switch p.Type {
	case "text", "output_text":
		return blankText(p.Text)
	case "message":
		some := false
		for _, c := range p.Content {
			if c.Refusal != "" || c.Text != "" && !blankText(c.Text) {
				return false
			}
			some = some || c.Text != ""
		}
		return some
	}
	return false
}

// streamEvent says what one server-sent event of a reply is, in any of the
// protocols an agent speaks: the start of a reply, its content, or an
// error — with the status that error stands for.
func streamEvent(ev []byte) (kind, status int, msg string) {
	name, data := eventFields(ev)
	if len(data) == 0 {
		return eventLead, 0, "" // SSE dispatches no event without data
	}
	return eventOf(name, data)
}

func eventFields(ev []byte) (name string, data []byte) {
	for ln := range bytes.SplitSeq(ev, []byte("\n")) {
		ln = bytes.TrimRight(ln, "\r")
		switch {
		case bytes.HasPrefix(ln, []byte("event:")):
			name = strings.TrimSpace(string(ln[6:]))
		case bytes.HasPrefix(ln, []byte("data:")):
			data = append(data, bytes.TrimSpace(ln[5:])...)
		}
	}
	return name, data
}

// eventOf is streamEvent of an event already read: its name, "" for
// none, and its data.
func eventOf(name string, data []byte) (kind, status int, msg string) {
	var v struct {
		Type     string          `json:"type"`
		Error    json.RawMessage `json:"error"`
		Message  json.RawMessage `json:"message"` // a Responses error's; an Anthropic start's is the message
		Code     json.RawMessage `json:"code"`    // a Responses error event's own
		Headers  json.RawMessage `json:"headers"` // an error event's, its wait among them (withCarriedWait)
		Response struct {
			Error             json.RawMessage `json:"error"`
			Status            string          `json:"status"`
			IncompleteDetails *struct {
				Reason string `json:"reason"`
			} `json:"incomplete_details"`
			Output json.RawMessage `json:"output"`
			Usage  *rUsage         `json:"usage"`
		} `json:"response"`
		Choices *[]struct {
			Delta        map[string]any `json:"delta"`
			FinishReason *string        `json:"finish_reason"`
		} `json:"choices"`
		// Anthropic's: a text delta's, or message_delta's stop_reason;
		// Responses': a string of text
		Delta        json.RawMessage `json:"delta"`
		ContentBlock streamPart      `json:"content_block"`
		Item         streamPart      `json:"item"`
		Part         streamPart      `json:"part"`
		Text         *string         `json:"text"`
		Candidates   *[]struct {
			Content struct {
				Parts []json.RawMessage `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		PromptFeedback struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
	}
	if err := decodeReply(data, &v); err != nil && err != errLeftOut {
		if lastEvent(name) && !json.Valid(data) {
			return eventError, http.StatusBadGateway, errEndedShort.Error()
		}
		return eventContent, 0, "" // [DONE], or what isn't ours to read
	}
	typ := v.Type
	if typ == "" {
		typ = name
	}
	errOf := func(raw json.RawMessage) (int, int, string) {
		msg := string(withEventHeaders(raw, v.Headers))
		var m string
		if json.Unmarshal(v.Message, &m) == nil && m != "" {
			msg += " " + m
		}
		if c := ""; !carries(raw) && json.Unmarshal(v.Code, &c) == nil && c != "" {
			// Responses' own error event says its code beside its
			// message, {"type":"error","code":"server_is_overloaded",…}:
			// read with only the message, an overload whose words don't
			// say so failed as a 502 (#9421)
			msg = c + " " + msg
		}
		if said := namedStatusOf(raw); said != 0 {
			// the error names its own status, and it is the one it fails
			// as (#4855), not the one its words guess
			return eventError, said, msg
		}
		return eventError, streamStatus(msg), msg
	}
	refusal := func(reason string) (int, int, string) {
		return eventRefusal, refusedStatus, refusedNote(reason)
	}
	switch {
	case typ == "error" || typ == "response.failed":
		raw := v.Error
		if len(v.Response.Error) > 0 && string(v.Response.Error) != "null" {
			raw = v.Response.Error
		}
		raw = withErrorType(raw, data)
		if len(raw) == 0 || string(raw) == "null" {
			// Responses' own error event: its code and message on it
			if note, ok := policyRefusal(data); ok {
				return eventRefusalError, refusedStatus, note
			}
		}
		if note, ok := policyRefusal(raw); ok {
			return eventRefusalError, refusedStatus, note
		}
		return errOf(raw)
	case len(v.Error) > 0 && string(v.Error) != "null":
		if note, ok := policyRefusal(v.Error); ok {
			return eventRefusalError, refusedStatus, note
		}
		return errOf(v.Error)
	// reasoning, before a word of the reply: held with it, and longer, for
	// a refusal after it to go to another as one with nothing said (#248)
	case typ == "content_block_start" && v.ContentBlock.thought(),
		typ == "content_block_delta" && anthropicDeltaThinks(v.Delta),
		(typ == "response.output_item.added" || typ == "response.output_item.done") && v.Item.thought(),
		(typ == "response.reasoning_summary_part.added" || typ == "response.reasoning_summary_part.done") && v.Part.thought(),
		typ == "response.reasoning_summary_text.delta", typ == "response.reasoning_text.delta",
		typ == "response.reasoning_summary_text.done", typ == "response.reasoning_text.done",
		typ == "response.reasoning.delta", typ == "response.reasoning.done",
		typ == "response.reasoning_summary.delta", typ == "response.reasoning_summary.done":
		return eventThinking, 0, ""
	// what only frames a reply, before anything is said in it — held with
	// its start, so a refusal after it can still go to another
	case typ == "content_block_start" && !v.ContentBlock.said(),
		typ == "content_block_stop",
		typ == "content_block_delta" && !anthropicDeltaSays(v.Delta),
		typ == "response.output_item.added" && !v.Item.said(),
		typ == "response.output_item.done" && !v.Item.said(),
		typ == "response.content_part.added" && !v.Part.said(),
		typ == "response.content_part.done" && !v.Part.said(),
		typ == "response.reasoning_summary_part.added" && !v.Part.said(),
		typ == "response.reasoning_summary_part.done" && !v.Part.said(),
		(typ == "response.output_text.delta" || typ == "response.reasoning_summary_text.delta" || typ == "response.reasoning_text.delta" || typ == "response.reasoning.delta" || typ == "response.reasoning_summary.delta") && string(v.Delta) == `""`,
		(typ == "response.output_text.done" || typ == "response.reasoning_summary_text.done" || typ == "response.reasoning_text.done" || typ == "response.reasoning.done" || typ == "response.reasoning_summary.done") && v.Text != nil && *v.Text == "":
		return eventLead, 0, ""
	// text that says nothing, before anything else was said: held as the
	// frames are, for an error after it to fail the try (eventBlank)
	case typ == "content_block_start" && v.ContentBlock.blank(),
		typ == "content_block_delta" && anthropicDeltaBlank(v.Delta),
		(typ == "response.output_item.added" || typ == "response.output_item.done") && v.Item.blank(),
		(typ == "response.content_part.added" || typ == "response.content_part.done") && v.Part.blank(),
		typ == "response.output_text.delta" && blankJSON(v.Delta),
		typ == "response.output_text.done" && v.Text != nil && blankText(*v.Text):
		return eventBlank, 0, ""
	case typ == "message_delta":
		var d struct {
			StopReason  string          `json:"stop_reason"`
			StopDetails json.RawMessage `json:"stop_details"`
		}
		if json.Unmarshal(v.Delta, &d) == nil && d.StopReason == "refusal" {
			return eventRefusal, refusedStatus, refusedDetail(d.StopReason, d.StopDetails)
		}
		if endsEmptyAnthropic(d.StopReason) {
			return eventEmptyEnd, 0, ""
		}
	case typ == "response.incomplete" || typ == "response.completed" && v.Response.Status == "incomplete":
		if d := v.Response.IncompleteDetails; d != nil {
			if r, ok := filterReasons[d.Reason]; ok {
				return refusal(r)
			}
		}
	case typ == "response.completed" && v.Response.Status != "incomplete" &&
		outputEmpty(v.Response.Output) && v.Response.Usage != nil && uncounted(v.Response.Usage.usage()):
		// completed, and the reply named its output empty and its usage
		// zero (#2471, MurmuredVelpro): no reply at all, as a translated
		// one that said nothing and counted nothing is (repliesCounted,
		// #2086). An event this reaches is one nothing was said before —
		// the hold lets the first content through and reads no event
		// beside it — so nothing of the try has reached the agent, and
		// the failure is still held for the group's next candidate
		return eventError, streamStatus(emptyCompleted), emptyCompleted
	case typ == "response.completed" && v.Response.Status == "completed" && !outputSays(v.Response.Output):
		// a reply's end; read before anything was said, it said nothing
		return eventEmptyEnd, 0, ""
	case typ == "" && v.Candidates != nil:
		// a Gemini chunk
		if r, ok := filterReasons[v.PromptFeedback.BlockReason]; ok {
			return refusal(r)
		}
		thinks, blank := false, false
		for _, c := range *v.Candidates {
			for _, p := range c.Content.Parts {
				var part struct {
					Text    string `json:"text"`
					Thought bool   `json:"thought"`
				}
				if json.Unmarshal(p, &part) == nil && part.Thought && part.Text != "" {
					thinks = true // its reasoning, said to nobody yet
					continue
				}
				if json.Unmarshal(p, &part) == nil && blankText(part.Text) {
					blank = true
					continue
				}
				if json.Unmarshal(p, &part) != nil || part.Text != "" || !bodyHas(p, `"text"`) {
					return eventContent, 0, "" // text, or a call
				}
			}
			if blank && c.FinishReason != "" {
				return eventContent, 0, "" // the reply's end, as it was
			}
			if r, ok := filterReasons[c.FinishReason]; ok {
				return refusal(r)
			}
			if endsEmptyGemini(c.FinishReason) {
				// thought text with it is no answer (#7446)
				return eventEmptyEnd, 0, ""
			}
			if c.FinishReason != "" {
				return eventContent, 0, ""
			}
		}
		if blank {
			return eventBlank, 0, ""
		}
		if thinks {
			return eventThinking, 0, ""
		}
		return eventLead, 0, ""
	case typ == "" && len(v.PromptFeedback.BlockReason) > 0:
		if r, ok := filterReasons[v.PromptFeedback.BlockReason]; ok {
			return refusal(r)
		}
	case typ == "ping", typ == "message_start", typ == "response.created", typ == "response.in_progress", typ == "response.queued":
		return eventLead, 0, ""
	case typ == "response.metadata":
		// the ChatGPT backend's word on the turn, ahead of the reply: its
		// safety buffering, moderation, a verification it recommends.
		// Taken for content, it let the stream through, and the
		// response.failed bio_policy after it went to Codex (#248)
		if bodyHas(data, `"safety_buffering"`) {
			return eventBuffering, 0, ""
		}
		return eventLead, 0, ""
	case strings.HasPrefix(typ, "codex."):
		// the ChatGPT backend's word on the account (codex.rate_limits),
		// ahead of the reply: taken for content, it let the stream
		// through, and a refusal after it (response.failed) went to the
		// agent rather than tried again
		return eventLead, 0, ""
	case typ == "" && v.Choices != nil:
		// a Chat chunk: the first says only who speaks
		thinks, blank := false, false
		for _, c := range *v.Choices {
			for k, x := range c.Delta {
				if k == "role" || x == nil || x == "" {
					continue
				}
				if t, ok := x.(string); ok && k == "content" && blankText(t) {
					blank = true
					continue
				}
				if k != "reasoning_content" && k != "reasoning" {
					return eventContent, 0, ""
				}
				thinks = true
			}
			if thinks && c.FinishReason == nil {
				continue
			}
			if c.FinishReason != nil {
				if blank && *c.FinishReason != "error" {
					return eventContent, 0, "" // the reply's end, as it was
				}
				if r, ok := filterReasons[*c.FinishReason]; ok {
					return refusal(r)
				}
				if *c.FinishReason == "error" {
					// WorkBuddy's and a DeepSeek harness's word for a turn
					// it failed, not finished (#2471): the failure an error
					// event is, held for the group's next candidate, where
					// taken for content it went to the agent and the try
					// stood as a success
					return eventError, streamStatus(finishFailed), finishFailed
				}
				if endsEmptyChat(*c.FinishReason) {
					// reasoning with it is no answer (#7446)
					return eventEmptyEnd, 0, ""
				}
				return eventContent, 0, ""
			}
		}
		if blank {
			return eventBlank, 0, ""
		}
		if thinks {
			return eventThinking, 0, ""
		}
		return eventLead, 0, ""
	}
	if replyEvent(typ) {
		return eventContent, 0, ""
	}
	// what isn't known to carry a reply only frames it: it lets the
	// stream through no more than a ping does. Taken for content, a 200
	// that sent only such frames went through, and the overloaded error
	// after them reached Codex with five candidates never asked
	// (Aliceonly on #1418). A stream that ends well is released whole
	return eventLead, 0, ""
}

// replyEvent tells whether an event, past the cases streamEvent tells
// apart, is one of a protocol's events that carry a reply or end it:
// Anthropic's blocks and stop, Responses' text, refusal, items, parts,
// calls and audio, and its end.
func replyEvent(typ string) bool {
	switch typ {
	case "content_block_start", "content_block_delta", "message_delta", "message_stop",
		"response.completed", "response.incomplete", "response.done":
		return true
	}
	rest, ok := strings.CutPrefix(typ, "response.")
	if !ok {
		return false
	}
	for _, p := range []string{"output_text.", "refusal.", "output_item.", "content_part.", "audio", "output_audio"} {
		if strings.HasPrefix(rest, p) {
			return true
		}
	}
	// a call's arguments or a hosted tool's progress: function_call_
	// arguments, custom_tool_call_input, web_search_call, mcp_call, ...
	return strings.Contains(rest, "_call") || strings.HasPrefix(rest, "mcp_")
}

// anthropicDeltaThinks tells whether an Anthropic content_block_delta is
// reasoning with something in it.
func anthropicDeltaThinks(raw json.RawMessage) bool {
	var d struct {
		Type     string `json:"type"`
		Thinking string `json:"thinking"`
	}
	return json.Unmarshal(raw, &d) == nil && d.Type == "thinking_delta" && d.Thinking != ""
}

// anthropicDeltaSays tells whether an Anthropic content_block_delta says
// anything: text or reasoning, or a call's input. A signature doesn't.
func anthropicDeltaSays(raw json.RawMessage) bool {
	var d struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Thinking string `json:"thinking"`
	}
	if json.Unmarshal(raw, &d) != nil {
		return true
	}
	switch d.Type {
	case "text_delta":
		return d.Text != ""
	case "thinking_delta":
		return d.Thinking != ""
	case "signature_delta":
		return false
	}
	return true
}

// anthropicDeltaBlank tells whether an Anthropic content_block_delta is
// text that says nothing (blankText).
func anthropicDeltaBlank(raw json.RawMessage) bool {
	var d struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	return json.Unmarshal(raw, &d) == nil && d.Type == "text_delta" && blankText(d.Text)
}

// blankJSON tells whether raw is a JSON string of blank text (blankText).
func blankJSON(raw json.RawMessage) bool {
	var t string
	return json.Unmarshal(raw, &t) == nil && blankText(t)
}

// errorCode is an error's code, or its type when it has none.
func errorCode(raw json.RawMessage) string {
	var e struct {
		Code any    `json:"code"`
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	if c, ok := e.Code.(string); ok && c != "" {
		return c
	}
	if c := errorCodeText(e.Code); len(c) > 3 {
		// a vendor's own number, no HTTP status: SenseTime's 100041
		// (#7050), which its type alone (invalid_request_error) doesn't
		// tell from any other 400
		return c
	}
	return e.Type
}

// errorCodeText is an error's code as text: a string as it is, a whole number
// in decimal (SenseTime's "code":100041), "" for anything else.
func errorCodeText(code any) string {
	switch c := code.(type) {
	case string:
		return c
	case float64:
		if c == math.Trunc(c) && math.Abs(c) < 1e15 {
			return strconv.FormatInt(int64(c), 10)
		}
	}
	return ""
}

// policyCode is an error code that names the vendor's usage policy:
// OpenAI's bio_policy ("This content was flagged for possible biological
// risk"), cyber_policy and the like (#248).
var policyCode = lazyre.New(`^[a-z]+_policy$`)

// sensitiveCode is how Volcengine Ark's errors say its filter refused the
// input or the reply: InputTextSensitiveContentDetected,
// OutputTextSensitiveContentDetected, SensitiveContentDetected and the
// image and video kinds of them.
var sensitiveCode = lazyre.New(`SensitiveContentDetected$`)

// flaggedWords are how OpenAI's invalid_prompt says the prompt was held to
// its usage policy, rather than malformed.
var flaggedWords = lazyre.New(`(?i)flagged|usage polic`)

// moderationWords are how a vendor's own error message says its content
// moderation turned the request's prompt or images away, where its code
// says nothing of it or the code is gone (a drawing's error keeps the
// message alone): a relay's 400 "image content moderation rejected (policy
// violation 1/15)" (#11111, tianxia3111), OpenAI's moderation_blocked
// "Your request was rejected by the safety system" and DALL·E's
// content_policy_violation "Your request was rejected as a result of our
// safety system", Azure's "Your task failed as a result of our safety
// system", DashScope's DataInspectionFailed "Input data may contain
// inappropriate content" and Ark's "the input text may contain sensitive
// information" where a path kept no code, and a Chinese relay's
// 内容审核未通过 / 图片审核不通过. Only words
// that name the moderation refusing or the content as against a policy:
// a 400 for a malformed request ("Invalid size", OpenAI's own `moderation`
// parameter given a bad value) names neither, and still stops.
var moderationWords = lazyre.New(`(?i)\bcontent[ _-]?moderation\b|\bmoderation[ _-]?(?:blocked|rejected|refused|failed|flagged)\b|\b(?:rejected|blocked|refused|flagged|filtered|failed) (?:by|as a result of|due to) (?:the |our )?(?:safety|moderation|content) (?:system|filters?|polic(?:y|ies))\b|\bcontent[ _-]?policy[ _-]?violation\b|\bmay contain (?:inappropriate content|sensitive information)\b|内容审核|审核(?:未|不)通过|(?:涉嫌|包含|含有)(?:违规|敏感)内容`)

// moderationAccountWords name an account or key beside moderation words:
// a vendor suspending the account over what it moderated, or a review of
// who holds it (实名认证审核未通过), speaks of the account, which
// moderationSaid leaves to the account's own reading.
var moderationAccountWords = lazyre.New(`(?i)\baccount\b|\borganization\b|\bapi[ _-]?key\b|账号|账户|实名|认证`)

// quotedWords are what a message quotes: a field's value, a stop
// sequence, the request's own text, in double quotes, curly quotes,
// backticks, or single quotes opened after no letter (so OpenAI's "safety
// system" keeps its apostrophes).
var quotedWords = lazyre.New("\"[^\"]*\"|“[^”]*”|`[^`]*`|(?:^|[^\\pL])'[^']*'")

// moderationSaid says an error's message is the vendor's content
// moderation refusing the request's content (moderationWords), and not an
// account's ruling (moderationAccountWords). What the message quotes is
// left out: a 400 saying a stop sequence "image content moderation
// rejected" is invalid is about the field. The content is the request's,
// not the account's: another member, another vendor, may take it, and
// nobody rests for it.
func moderationSaid(msg string) bool {
	msg = quotedWords.ReplaceAllString(msg, " ")
	return moderationWords.MatchString(msg) && !moderationAccountWords.MatchString(msg)
}

// anthropicSafeguardsWords are Anthropic's safeguards/AUP refusal messages
// (Claude Code's "API Error: Opus 5.5's safeguards flagged this message
// (https://www.anthropic.com/legal/aup)...", Anthropic's AUP URL in an
// error message, or a relay's "This request was refused by Anthropic's...").
// Matched only inside a parsed error object's own message, never in echoed
// prompts or replies (#10216, oranguice).
var (
	safeguardsFlaggedWords = lazyre.New(`(?i)\bsafeguards flagged this message\b`)
	anthropicAUPWords      = lazyre.New(`(?i)anthropic\.com/legal/aup\b`)
	anthropicRefusedWords  = lazyre.New(`(?i)\b(?:this )?request was refused by anthropic(?:'s)?\b`)
	// Anthropic API's 400 invalid_request_error for content filtering,
	// optionally prefixed with a provider's name ("Claude: Output blocked...").
	anthropicContentFilterWords = lazyre.New(`(?i)^(?:[^:\n]{1,60}:\s*)?output blocked by content filtering policy\.?$`)
)

// anthropicSafeguardsText reports whether an error's own message is
// Anthropic's safeguards/AUP refusal.
func anthropicSafeguardsText(msg string) bool {
	return safeguardsFlaggedWords.MatchString(msg) ||
		anthropicAUPWords.MatchString(msg) ||
		anthropicRefusedWords.MatchString(msg)
}

// safeguardsAUPRefusal reports whether a policyRefusal note is Anthropic's
// safeguards/AUP refusal, which skips all remaining Anthropic/Claude
// candidates rather than spreading flags across clean Claude accounts (#10216).
func safeguardsAUPRefusal(note string) bool {
	return strings.HasPrefix(note, "safety filter: safeguards")
}

// magpieRefusedLine is the line another magpie ends its error with when
// its member's safety filter refused the request and nobody there
// answered it (refusalTold, refusedError): "magpie: <model> refused this
// request (safety filter: <code>) via <provider>", in a 400 with no code
// of its own. Its code is the submatch.
var magpieRefusedLine = lazyre.New(`(?:^|\n)(?:MegaPie|magpie): [^\n]* refused this request \(safety filter: ([^)\s]+)\) via `)

// Some non-2xx responses carry their error in an SSE frame (#11736).
func errorPayload(raw []byte) []byte {
	if frame := bytes.TrimSpace(raw); bytes.HasPrefix(frame, readEventField) {
		if end := eventEnd(frame); end >= 0 {
			frame = frame[:end]
		}
		if name, data := eventFields(frame); name == "error" {
			raw = data
		}
	}
	return provider.Unechoed(raw)
}

// policyRefusal tells whether an error — an error object, a body holding
// one, or a stream's error event — is the vendor's safety filter refusing
// the request: Azure's content_filter, OpenAI's content_policy_violation,
// bio_policy and invalid_prompt flagged as against its usage policy. It is
// not the request at fault, as another 400 is: another account or model
// may answer it (#248). It reads what the vendor said, not the request
// a relay echoes in its error (provider.Unechoed, #10873).
func policyRefusal(raw []byte) (string, bool) {
	raw = errorPayload(raw)
	if said, ok := nimScreened(raw); ok {
		return refusedNote("content_safety") + " — " + said, true
	}
	var e struct {
		Code    any    `json:"code"`
		Type    string `json:"type"`
		Message string `json:"message"`
		Error   *struct {
			Code    any    `json:"code"`
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return "", false
	}
	code, typ, msg := e.Code, e.Type, e.Message
	if e.Error != nil {
		code, typ, msg = e.Error.Code, e.Error.Type, e.Error.Message
	}
	c, _ := code.(string)
	if c == "" {
		c = typ
	}
	// OpenRouter's canonical type says a refusal its type and code don't:
	// invalid_request_error on Messages, the number 403 on Chat
	c = cmp.Or(typedRefusal(raw), c)
	note := func(reason string) (string, bool) {
		if msg = strings.TrimSpace(msg); msg != "" {
			// long enough for the vendor's own advice after its words:
			// Factory's "start a new session…" and OpenAI's Daybreak
			// link were cut off at 300
			if len(msg) > 1000 {
				msg = msg[:1000] + "…"
			}
			return refusedNote(reason) + " — " + msg, true
		}
		return refusedNote(reason), true
	}
	if anthropicSafeguardsText(msg) {
		msg = beforeMagpieSays(msg)
		return note("safeguards")
	}
	switch r, ok := filterReasons[c]; {
	case ok:
		return note(r)
	case policyCode.MatchString(c), sensitiveCode.MatchString(c):
		return note(c)
	case c == "1301" && strings.Contains(msg, "敏感"):
		// Zhipu's: "系统检测到输入或生成内容可能包含不安全或敏感内容"
		return note("sensitive")
	case c == "invalid_prompt" && flaggedWords.MatchString(msg):
		return note(c)
	case strings.TrimSpace(msg) == highRiskRefusal:
		return note("high risk")
	case strings.Contains(msg, "new_sensitive") && (errorCodeText(code) == "1026" || strings.HasSuffix(strings.TrimSpace(msg), "(1026)")):
		return note("sensitive")
	case errorCodeText(code) == senseTimeRefusedCode && senseTimeRefusedWords.MatchString(msg):
		return note(senseTimeRefusedCode)
	case anthropicContentFilterWords.MatchString(strings.TrimSpace(msg)):
		return note("content_filter")
	case moderationSaid(msg):
		// the vendor's moderation in its own message, with no code of it
		// (#11111): a chat's group asks the next member, as for a code
		return note("moderation")
	}
	if m := magpieRefusedLine.FindStringSubmatch(msg); m != nil {
		// another magpie's refusal (a remote magpie a provider points
		// at): its member's filter refused, which is about the content,
		// not this account, as every refusal is (Winnie7572 on X: the
		// group ended at it). Its member's words go on, without its line.
		msg = beforeMagpieSays(msg)
		return note(m[1])
	}
	if m := xaiConvLine.FindStringSubmatch(msg); m != nil {
		msg = beforeMagpieSays(msg)
		return note(m[2])
	}
	return "", false
}

// nimScreenedWords are NVIDIA NIM's whole message when its content safety
// screening turns the request's input away, with HTTP 422: "input
// rejected by content safety screening" (till on Discord, a speed group's
// thinkingmachines/finkling-2-small member). The input is refused, not the
// key: another member's model may answer it.
var nimScreenedWords = lazyre.New(`(?i)^input rejected by content safety screening\.?$`)

// nimScreened is NVIDIA NIM's screening refusal (nimScreenedWords) and its
// words, read from the error's own message only: NVIDIA's problem+json
// detail ({"type":"about:blank","title":…,"status":422,"detail":…}, as its
// gateway answers), FastAPI's detail, an OpenAI error object's message or
// a bare error string. Only that message, whole: a 422 with other words,
// or a body that quotes them elsewhere (an input echo, an answer), is not
// one.
func nimScreened(raw []byte) (string, bool) {
	if !gjson.ValidBytes(raw) {
		return "", false
	}
	v := gjson.ParseBytes(raw)
	if !v.IsObject() {
		return "", false
	}
	for _, k := range []string{"detail", "message", "error.message", "error"} {
		m := v.Get(k)
		if m.Type != gjson.String {
			continue
		}
		if said := strings.TrimSpace(m.String()); nimScreenedWords.MatchString(said) {
			return said, true
		}
	}
	return "", false
}

// senseTimeRefusedCode is the code SenseTime's content safety check
// refuses a request's input or reply with, in an HTTP 400, at Raccoon
// (商汤小浣熊) and SenseNova: {"error":{"code":100041,"message":
// "Inappropriate input/output rejected for security reasons","param":null,
// "type":"invalid_request_error"}} (#7050, Morphone0429; QingLong-C again
// on 0.1.4656 through ZCode). The same request sent again was answered:
// it is the request's content, not the account, so the group's next
// member is asked and nobody rests. Read only from the error object's own
// code, a number there, and only with senseTimeRefusedWords in its own
// message: another vendor's 100041, or a 400 that quotes the words, is
// not one.
const senseTimeRefusedCode = "100041"

// senseTimeRefusedWords are SenseTime's words beside senseTimeRefusedCode,
// in the message as the vendor said it or as magpie keeps it, the
// provider's name before it ("商汤小浣熊: Inappropriate input/output …").
var senseTimeRefusedWords = lazyre.New(`(?i)\binappropriate input/output\b`)

// highRiskRefusal is an error's whole message that is a refusal with no
// code beside it (#2400, Jichao: what the agent showed, the vendor not
// known). It says the request was turned away, not the account, so it goes
// to the next candidate as other refusals do and rests nobody. Only an
// error's own message is matched, and only whole: an answer quoting it is
// an answer.
const highRiskRefusal = "The request was rejected because it was considered high risk"

// filterRefused is a stream's error event (its data) as an Event carries
// it when it is the vendor's safety filter refusing the request: its code
// (refusedCode), status refusedStatus, and an error of the request's own
// (Said) with that code. A client answered whole is then told it as a 400
// refusal, which the hold reads as one (policyRefusal) and asks the next
// account, resting nobody; without the status it was answered 502
// api_error, asked again on every account, and each one rested (#3274: a
// Codex account's response.failed cyber_policy, its error with no type).
// A code policyRefusal doesn't know as a refusal goes as content_filter,
// for the hold to know it still. Not a refusal, it is "", 0 and nil.
func filterRefused(data string) (string, int, json.RawMessage) {
	code := refusedCode(data)
	if code == "" {
		return "", 0, nil
	}
	said := code
	c, _ := json.Marshal(map[string]string{"code": code})
	if _, ok := policyRefusal(c); !ok {
		said = "content_filter"
	}
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"type": "invalid_request_error", "code": said}})
	return code, refusedStatus, b
}

// refusedCode is the code of a stream's error event (its data) when it is
// the vendor's safety filter refusing, for a translation of it to keep:
// said in another protocol as only its message, ChatGPT's bio_policy read
// to Claude Code as any failure, and the account was set aside for it
// rather than the next asked as after a refusal (#248).
func refusedCode(data string) string {
	var v struct {
		Error    json.RawMessage `json:"error"`
		Response struct {
			Error json.RawMessage `json:"error"`
		} `json:"response"`
	}
	if json.Unmarshal([]byte(data), &v) != nil {
		return ""
	}
	for _, raw := range []json.RawMessage{v.Response.Error, v.Error, json.RawMessage(data)} {
		if len(raw) == 0 || string(raw) == "null" {
			continue
		}
		raw = withErrorType(raw, []byte(data))
		if _, ok := policyRefusal(raw); ok {
			if name := typedRefusal(raw); name != "" {
				return name
			}
			if c := errorCode(raw); c != "" && c != "error" {
				return c
			}
			return "content_filter"
		}
	}
	return ""
}

// errorReply says whether a reply that came whole under a success status
// is only an error: OpenAI's or Gemini's {"error":{…}}, Anthropic's
// {"type":"error","error":{…}}, a Responses object whose error is set —
// with no reply beside it. msg is what it says (provider.APIError), and
// status what it stands for (streamStatus), as the same error said in a
// stream is read: a relay that answers OpenAI's TPM limit as a 200 fails
// as its 429 would, asked again in a moment, not as a reply that went
// through (monater on Discord).
func errorReply(body []byte) (status int, msg string, ok bool) {
	b := bytes.TrimSpace(body)
	if len(b) == 0 || b[0] != '{' {
		return 0, "", false
	}
	var v struct {
		Error      json.RawMessage   `json:"error"`
		Choices    []json.RawMessage `json:"choices"`
		Content    []json.RawMessage `json:"content"`
		Candidates []json.RawMessage `json:"candidates"`
		Output     []json.RawMessage `json:"output"`
		Status     string            `json:"status"`
	}
	if decodeJSONView(b, &v) != nil || !carries(v.Error) || len(v.Choices)+len(v.Content)+len(v.Candidates) > 0 ||
		len(v.Output) > 0 && v.Status != "failed" {
		return 0, "", false
	}
	var e struct {
		Message any `json:"message"`
		Type    any `json:"type"`
		Code    any `json:"code"`
		Status  any `json:"status"`
	}
	var said string
	if json.Unmarshal(v.Error, &said) == nil {
		if strings.TrimSpace(said) == "" {
			return 0, "", false
		}
	} else if json.Unmarshal(v.Error, &e) != nil || e.Message == nil && e.Type == nil && e.Code == nil && e.Status == nil {
		return 0, "", false
	}
	if said := namedStatusOf(withErrorType(v.Error, b)); said != 0 {
		// the error names its own status (#4855)
		return said, provider.APIError(b, "the upstream reported an error"), true
	}
	words := wordsOf(b)
	return streamStatusWords(string(words), words), provider.APIError(b, "the upstream reported an error"), true
}

// namedStatus is the status an error carried under a 200 names for
// itself (#4855): its error object's own (namedStatusOf), or, as words
// alone (a reply's error text), the status they name (textStatus). 0
// when it names none.
func namedStatus(body []byte) int {
	var v struct {
		Error json.RawMessage `json:"error"`
	}
	if b := bytes.TrimSpace(body); len(b) > 0 && b[0] == '{' {
		if json.Unmarshal(b, &v) == nil && carries(v.Error) {
			return namedStatusOf(withErrorType(v.Error, b))
		}
		return 0
	}
	return textStatus(string(body))
}

// namedEventStatus is the status a well-formed stream error event names
// for itself (namedStatusOf), its response's error's first, else its own
// error's; 0 when it names none. Only carriedError read it, for an error
// in a shape its protocol's decoder can't read: an Anthropic event's
// {"type":"error","error":{"type":"permission_error","status":403,…}},
// as the agy-cli plugin ends a stream for an account Google suspended,
// was read by its words as a 502, so the account was not set aside as
// suspended and the request was sent to it again and again (plugins#1563:
// tries=10 in a minute, each a new agy session at Google).
func namedEventStatus(data string) int {
	var v struct {
		Error    json.RawMessage `json:"error"`
		Response struct {
			Error json.RawMessage `json:"error"`
		} `json:"response"`
	}
	if json.Unmarshal([]byte(data), &v) != nil {
		return 0
	}
	d := []byte(data)
	return cmp.Or(namedStatusOf(withErrorType(v.Response.Error, d)), namedStatusOf(withErrorType(v.Error, d)))
}

// namedStatusOf is the status an error object names for itself (#4855):
// a plugin that ends an OpenAI-compatible stream after its 200 can only
// say what went wrong in the frame, and the status it names there is the
// routing signal. A number 400–599 on a member of its own, status first,
// then code as Gemini's relays carry it (a string code is not a status);
// else the one its canonical type stands for (typedStatus); else the
// status its message names in words (textStatus). 0 when it
// names none, when its words say the request is too long (its overflow is
// read from the words, wherever it is said), and for magpie's own words,
// which a magpie relayed to says too (magpieSaid).
func namedStatusOf(errRaw []byte) int {
	if !carries(errRaw) {
		return 0
	}
	var e struct {
		Code    json.RawMessage `json:"code"`
		Status  json.RawMessage `json:"status"`
		Message json.RawMessage `json:"message"`
	}
	var msg string
	if json.Unmarshal(errRaw, &msg) != nil {
		if json.Unmarshal(errRaw, &e) != nil {
			return 0
		}
		json.Unmarshal(e.Message, &msg)
	}
	if magpieSaid(msg) || tooLong(http.StatusBadRequest, msg) {
		return 0
	}
	num := func(raw json.RawMessage) int {
		// a string code ("429", Zhipu's "1113") is the vendor's own
		// code, not a status: json.Number would take a quoted number
		var n json.Number
		if len(raw) == 0 || raw[0] < '0' || raw[0] > '9' || json.Unmarshal(raw, &n) != nil {
			return 0
		}
		if i, err := n.Int64(); err == nil && i >= 400 && i < 600 {
			return int(i)
		}
		return 0
	}
	for _, raw := range []json.RawMessage{e.Status, e.Code} {
		if n := num(raw); n != 0 {
			return n
		}
	}
	return cmp.Or(typedStatus(errRaw), textStatus(msg))
}

// typedStatus is the status an error's canonical type stands for
// (provider.TypedError), 0 when it names none, or names an overflow, which
// is read from the words wherever it is said, its type's among them.
func typedStatus(raw []byte) int {
	name, status := provider.TypedError(raw)
	if name == "context_length_exceeded" {
		return 0
	}
	return status
}

// typedRefusal is an error's canonical type when it says a content policy
// refused the request, "" otherwise.
func typedRefusal(raw []byte) string {
	switch name, _ := provider.TypedError(raw); name {
	case "content_policy_violation", "refusal":
		return name
	}
	return ""
}

// withErrorType is an error object with the canonical type that what it
// came in, a body or a stream's event, names beside it, as a Responses
// object does. errRaw as it is when it names its own, or none is named.
func withErrorType(errRaw json.RawMessage, from []byte) json.RawMessage {
	if len(errRaw) == 0 || errRaw[0] != '{' {
		return errRaw
	}
	name, _ := provider.TypedError(from)
	if name == "" {
		return errRaw
	}
	if own, _ := provider.TypedError(errRaw); own != "" {
		return errRaw
	}
	var e map[string]json.RawMessage
	if json.Unmarshal(errRaw, &e) != nil {
		return errRaw
	}
	e["error_type"], _ = json.Marshal(name)
	b, err := json.Marshal(e)
	if err != nil {
		return errRaw
	}
	return b
}

// httpSaid is a status an error's words name as one, "(HTTP 503)" or
// "（HTTP 503）": a plugin that can't fail its 200 any more puts its
// upstream's status in its message (mycf_711's wps-lingxi rows,
// "灵犀上游返回 AIError：AI服务异常（上游暂时不可用，可重试）（HTTP 503）").
var httpSaid = lazyre.New(`[(（]\s*HTTP\s*(429|5\d\d)\s*[)）]`)

// textStatus is the status an error's words name (httpSaid), 0 when they
// name none, or say the request is too long, or are magpie's own. Only a
// rate limit or a server's failure is read so: a 4xx a message quotes may
// be about anything it fetched, not the request.
func textStatus(msg string) int {
	if magpieSaid(msg) || tooLong(http.StatusBadRequest, msg) {
		return 0
	}
	m := httpSaid.FindStringSubmatch(msg)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// A relayed error from an older gateway can quote a status from the
// conversation. Only its full diagnostic identifies it as local (#4855).
func magpieSaid(msg string) bool {
	for _, marker := range [...]string{
		emptyReply, "MegaPie ended this reply",
		"the model's reasoning was stuck in a loop before it said anything; asked again",
		"This reply was stopped: the model's reasoning was stuck in a loop, its last ",
		"This reply was stopped: the model's text was stuck in a loop, its last ",
		"This reply was stopped: the model's tool call was stuck in a loop, its last ",
		"This reply was stopped: the model's tool call was stuck writing blank space, its last ",
		"这条回复已停止：模型的推理陷入了循环，最近 ",
		"这条回复已停止：模型的正文陷入了循环，最近 ",
		"这条回复已停止：模型的工具调用陷入了循环，最近 ",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// withEventHeaders is an error event's error with the headers the event
// says beside it, {"type":"error","error":{…},"headers":{"retry-after":…}}
// as Codex reads them (codex-rs sse/responses.rs, parse_error_event), for
// the wait among them to be read from the failure's body
// (withCarriedWait). raw as it is when it has headers of its own, isn't
// an object, or the event says none.
func withEventHeaders(raw, headers json.RawMessage) json.RawMessage {
	h := bytes.TrimSpace(headers)
	r := bytes.TrimSpace(raw)
	if len(h) == 0 || h[0] != '{' || len(r) < 2 || r[0] != '{' || r[len(r)-1] != '}' || gjson.GetBytes(r, "headers").Exists() {
		return raw
	}
	inner := bytes.TrimSpace(r[1 : len(r)-1])
	out := append([]byte(`{"headers":`), h...)
	if len(inner) > 0 {
		out = append(append(out, ','), inner...)
	}
	return append(out, '}')
}

// streamStatus is the status an error in a stream stands for, as a vendor
// would have answered it before streaming.
func streamStatus(msg string) int {
	return streamStatusWords(msg, wordsOf([]byte(msg)))
}

func streamStatusWords(msg string, words []byte) int {
	l := strings.ToLower(msg)
	switch {
	case strings.Contains(msg, claudeTUIErrLead):
		// magpie's own TUI refusal/startup error relayed in a stream is
		// never an upstream quota, credit, or rate-limit refusal even
		// when the quoted screen mentions a usage limit
		return http.StatusBadGateway
	case tooLong(http.StatusBadRequest, msg):
		// before the quota words: the ChatGPT backend's response.failed
		// for a Codex conversation past the model's window says
		// "context_length_exceeded", whose "exceeded" read as a rate
		// limit, and the same request was sent again and again (#1944)
		return 400
	case originGuess.MatchString(msg):
		// a CDN's page for the server behind it failing (Cloudflare's
		// "This typically indicates the origin is overloaded or
		// misconfigured", #10287): its bad gateway, not a vendor
		// overloaded, nor its "invalid … response" a request at fault
		return http.StatusBadGateway
	case strings.Contains(l, "overloaded"):
		return 529
	case demanded(words):
		// the vendor too busy for anyone just now ("We're experiencing
		// high demand right now … or upgrade to a monthly subscription"),
		// as overloaded, never a 402 (煮酒 on Discord, 12-07)
		return 529
	case creditWords.Match(words) && !strings.Contains(l, "rate"):
		// the words without a plugin's own (compat.VendorWords): AutoClaw's
		// "credits route" is how the plugin checked the sign-in
		return 402
	case strings.Contains(l, "rate_limit"), strings.Contains(l, "rate limit"), strings.Contains(l, "too many"), quotaSaid(msg):
		return 429
	case unservedWords.MatchString(msg):
		return 400
	case strings.Contains(l, "invalid"), strings.Contains(l, "context_length"), strings.Contains(l, "too long"):
		return 400
	}
	return 502
}

// pinTo is cands narrowed to the account a request names in AccountHeader
// (its user, or its id in the routing trace), and pl with them. Nothing
// else is tried in its place: a caller that names one account asks about
// that one. The error says why none is left: no such account, one that
// doesn't list the model, or one resting. A name that isn't ASCII comes
// percent-encoded (pinnedName), and matches as written or decoded.
//
// One the user turned off is found too, when no account routing plans is
// named (pinOff): it is sent the request alone, as Test on account…
// sends one a test (tmr11235 on X: a plugin testing an account before it
// is turned on). offOK is false for a caller held to limits (keyHolds,
// accountHolds), which is told no rather than reaching it.
//
// sc is what the caller may be told and use (pinScopeOf): an account it
// may not be told of is said as the request named it, and left out of the
// list of those there are; one it may not use is answered as no such
// account, so naming one finds out nothing of it. nil is everything.
func pinTo(raw string, cands []candidate, pl planned, from provider.Protocol, offOK bool, sc *pinScope) ([]candidate, planned, int, string) {
	want := pinnedName(raw)
	told, uses := sc.told, sc.uses
	name := func(w Weighed) string {
		if told(w) {
			return w.shown()
		}
		return strconv.Quote(want)
	}
	// notFound is the answer for no such account, naming those the caller
	// may be told of: also the one for an account it may not be told of,
	// so a held key learns nothing of one by naming it
	notFound := func() string {
		// each as the header takes it, with the name the user gave it beside
		var have, said []string
		for _, w := range append(slices.Clone(pl.order), pl.left...) {
			if (w.Kind == "account" || w.Kind == "key") && w.Who != "" && told(w) && !slices.Contains(have, w.Who) {
				have = append(have, w.Who)
				s := w.Who
				if n := w.shown(); n != w.Who {
					s += " (" + n + ")"
				}
				said = append(said, s)
			}
		}
		msg := fmt.Sprintf("%s: no account %q serves this model", AccountHeader, want)
		if len(said) > 0 {
			msg += "; its accounts are " + strings.Join(said, ", ")
		}
		return msg
	}
	// by its stable id too, as AccountsPath lists it: "<provider>/<id>",
	// or the id alone; a key so, whatever it is named
	targets := pinTargets(want, append(slices.Clone(pl.order), pl.left...))
	match := func(w *Weighed, c *candidate) bool {
		return strings.EqualFold(want, w.Who) || want == w.ID || strings.EqualFold(raw, w.Who) || raw == w.ID || pinnedBy(targets, *w, c)
	}
	var out []candidate
	var order []Weighed
	var rests []string
	for i := range min(len(cands), len(pl.order)) {
		c, w := &cands[i], &pl.order[i]
		if !match(w, c) {
			continue
		}
		r, ok := restOf(c.restKey())
		if !ok && c.restID() != c.restKey() {
			r, ok = restOf(c.restID())
		}
		if ok {
			if told(*w) {
				rests = append(rests, fmt.Sprintf("%s rests until %s (%s)", c.label(), r.Until.Format(time.RFC3339), r.Why))
			} else {
				rests = append(rests, fmt.Sprintf("%q rests until %s", want, r.Until.Format(time.RFC3339)))
			}
			continue
		}
		out, order = append(out, cands[i:i+1]...), append(order, pl.order[i:i+1]...)
	}
	if len(out) > 0 {
		return out, planned{order: order}, 0, ""
	}
	if len(rests) > 0 {
		return nil, pl, http.StatusTooManyRequests, AccountHeader + ": " + strings.Join(rests, "; ") + "; no other account is tried in its place"
	}
	// an account or key the user's own list in magpie leaves the model
	// out of (provider.AccountServes) is told so, and where to change it:
	// the plan's wording sent a user to the vendor's plan for a list
	// magpie kept (#8603)
	localList := func(w Weighed) string {
		return fmt.Sprintf("%s: %s's own list of models in MegaPie leaves out %s. Add it in Providers → the account's Models, or with megapie provider account-models %s", AccountHeader, name(w), w.Model, w.Provider)
	}
	for _, w := range pl.left {
		if !match(&w, nil) {
			continue
		}
		switch {
		case !uses(w):
			return nil, pl, http.StatusNotFound, notFound()
		case w.Held:
			return nil, pl, http.StatusForbidden, fmt.Sprintf("%s: the gateway key may not use %s's account", AccountHeader, name(w))
		case w.Capped > 0 && told(w):
			msg, _ := cappedError(w.Model, heldForKey(sc != nil && sc.keyed, nil, []Weighed{w}), time.Now())
			return nil, pl, http.StatusTooManyRequests, AccountHeader + ": " + msg + "; no other account is tried in its place"
		case w.Capped > 0:
			return nil, pl, http.StatusTooManyRequests, fmt.Sprintf("%s: %s is past the cap MegaPie sets on it; no other account is tried in its place", AccountHeader, name(w))
		case w.Barred:
			return nil, pl, http.StatusBadRequest, localList(w)
		default:
			return nil, pl, http.StatusBadRequest, fmt.Sprintf("%s: %s's plan doesn't list %s", AccountHeader, name(w), w.Model)
		}
	}
	if c, w, found := pinOff(raw, want, targets, cands, pl, from); found {
		switch {
		case !uses(w):
			return nil, pl, http.StatusNotFound, notFound()
		case !offOK:
			return nil, pl, http.StatusForbidden, fmt.Sprintf("%s: %s is turned off in MegaPie, and a gateway key held to limits doesn't send to an account that is off", AccountHeader, name(w))
		case w.Unlisted:
			return nil, pl, http.StatusBadRequest, localList(w)
		}
		w.Unlisted = false
		return []candidate{c}, planned{order: []Weighed{w}}, 0, ""
	}
	return nil, pl, http.StatusNotFound, notFound()
}

// pinnedName is the account AccountHeader names, raw as the request sent
// it. A header value is ASCII on the wire, and fetch refuses to send one
// that isn't, so a user named in other letters (北冥, plugins#615) is sent
// percent-encoded (encodeURIComponent): it is read back decoded. A value
// that isn't a valid encoding of UTF-8 is the name as written.
func pinnedName(raw string) string {
	if !strings.Contains(raw, "%") {
		return raw
	}
	if d, err := url.PathUnescape(raw); err == nil && utf8.ValidString(d) {
		return strings.TrimSpace(d)
	}
	return raw
}
