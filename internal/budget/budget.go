// Package budget holds each gateway key to its own limit (#585): what a
// key has used in its window is summed from usage.jsonl, the records the
// Usage page shows, so it survives a restart; a request is let in only
// while the key has something left after what its requests in flight are
// expected to use, and those are settled with what the call recorded.
//
// The rules:
//   - A call counts in the window it started in (its record's time).
//     Windows are calendar ones in local time, or cycles of N days from
//     when the limit was set (access.Limit.Window). A reset (#1509)
//     starts the window again from then: what came before it doesn't
//     count, tokens and cost alike.
//   - Tokens are a call's uncached input, output and cache writes, and
//     its cache reads when the limit says so; cost is an estimate at the
//     Usage page's prices, and a call with no known price adds none.
//   - A request refused before any upstream (no model, a refusal like
//     this one) uses nothing, nor does one the vendor turned away; a call
//     that failed on the way counts what it had used by then.
//   - A reply is settled when it ends, with the usage its vendor reported.
//     What the vendor didn't say counts at the gateway's estimate, of what
//     was asked and what came of the reply (usage.Record.WithEstimates): a
//     stream asked for without its usage, one cut off before it. Unknown
//     is never nothing.
//   - While a request is in flight it holds a reservation: what the
//     latest calls like it came to, for a body of its size (Expect),
//     whatever the window has seen; while nobody has made one, the most
//     it may come to. A request is let in while used + reserved is under
//     the cap, so parallel requests overshoot by about one call. One
//     turned away for those in flight alone is told to try again soon
//     (HeldRetry), not when the window ends.
//   - A limit can follow one subscription account's window ("account",
//     ljayic on X): it starts and resets when the account's 5 hours or
//     week does, as the account's last reading says (provider
//     .AccountWindow). While that isn't known (no reading, the read
//     failing, the window over with no reading since), the reset is
//     unknown and the window counts from the latest time known to be no
//     later than its start (the reset that passed, else when the limit
//     was set or reset): never fewer calls than the real window, so the
//     key is never let through or reset on a guess. A key refused then
//     is told to try again in five minutes (unknownRetry).
//   - An "account" limit can stop at a share of the account's window
//     (access.Limit.UsedPct, pppuuu on Discord): the key is refused once
//     the vendor's last reading says the window is that much used,
//     whatever the key spent itself, so the rest is the owner's. The
//     share is the cached reading (provider.AccountWindowUsed), never
//     asked on the request's path. While it isn't known (no reading, the
//     window over with no reading since) the key is refused too, a key
//     limit failing closed, and told to try again in a minute
//     (unknownUsedRetry), as the accounts are read again meanwhile.
//   - A key can have several limits, each in its own window (#2227: 5
//     hours and a week, as a subscription's): a request is let in only
//     while every one has something left, and its reservation is held
//     in each window.
//   - A limit can count only some models' calls (access.Limit.Models,
//     zola_xynb on X): "<provider>/<model>" or "<provider>/*", matched
//     against the provider and model that answered each call, by every id
//     the model goes by (provider.CountedAs): another way to write it that
//     its vendor takes too is neither free of the limit nor let in past
//     it. A request that names such a model is refused here once that
//     limit is spent, and holds its reservation there; a routing group's,
//     or a fallback's, goes on to the models outside it, as the gateway
//     leaves a spent limit's models out of every route's candidates
//     (Spent). A group's request holds no reservation in a model's limit,
//     so parallel requests through groups can go over it by about one call
//     each.
//   - Only requests that came with a gateway key are limited: from
//     another computer one is required; on this one a request without one
//     (or with a token that is no key) isn't limited.
//   - A log that is there and can't be read whole is no $0 (#11204). A
//     window read before goes on from its sum, which Append counts up; one
//     that began meanwhile goes by this process's own count, when no one
//     else wrote to the log since it began (usage.OwnCallsSince). With
//     neither, what the key has used isn't known: a token or cost cap
//     refuses it, said as that and not as used up (Status.Unread), until
//     the log can be read. It is tried again within minutes, and the
//     client told to try again in one (unreadRetry). A stop at a share of
//     an account's window needs no log. An archived part of the log that
//     is broken says nothing of a window that began since it was last
//     written: that one is counted from the rest (usage.WholeLog).
package budget

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/gwbudget"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// sums is what a key's calls came to in a window.
type sums struct {
	start time.Time
	// scope is the limit's access.Limit.Scope, "" for the whole key, and
	// models its patterns
	scope                                string
	models                               []string
	calls                                int
	input, output, cacheRead, cacheWrite int64
	cost                                 float64
	unpriced                             int
	// own: not read from the log but counted by this process from before
	// the window began, for when the log can't be read (sumsFor)
	own bool
	// unread is why the log couldn't be read, nil when it was: the counts
	// are then 0 and say nothing
	unread *usage.LogFault
}

// needsLog says l has a cap on what the log's calls came to; one with a
// stop alone goes by the account's reading.
func needsLog(l *access.Limit) bool { return l.Tokens > 0 || l.Cost > 0 }

// add counts r, with its estimates, in s. A try that failed and handed the
// request on (usage.Record.HandedOn) is counted for what it billed, not as
// a call: the request is the row that ends it, and every such try has a row
// now, a 429 too (Dazzle_sys on X).
func (s *sums) add(r usage.Record, cost float64, priced bool) {
	if !r.HandedOn {
		s.calls++
	}
	s.input += int64(r.Input)
	s.output += int64(r.Output)
	s.cacheRead += int64(r.CacheRead)
	s.cacheWrite += int64(r.CacheWrite)
	s.cost += cost
	if !priced {
		s.unpriced++
	}
}

// counts says r is a call of the models s counts, by any id its model goes
// by (names): every call, for the whole key.
func (s *sums) counts(r usage.Record, names namer) bool {
	return s.scope == "" || access.Counts(s.models, names(r))
}

// namer is the ids the model of a call goes by.
type namer func(usage.Record) provider.CountedNames

// newNamer is a namer that asks a provider's lists once for each model it
// answered with, for a read of many calls.
func newNamer() namer {
	of := map[[2]string]provider.CountedNames{}
	return func(r usage.Record) provider.CountedNames {
		k := [2]string{r.Provider, r.Model}
		n, ok := of[k]
		if !ok {
			n = provider.CountedAs(r.Provider, r.Model)
			of[k] = n
		}
		return n
	}
}

func (s *sums) tokens(l *access.Limit) int64 {
	n := s.input + s.output + s.cacheWrite
	if l != nil && l.CacheReads {
		n += s.cacheRead
	}
	return n
}

type held struct {
	n      int
	tokens int64
	cost   float64
}

// A reservation stays in the window where the request began, even if it
// finishes after the next one has started.
type window struct {
	key   string
	start int64 // the window's start as Unix seconds
	// the limit's Since to the nanosecond, 0 for none: a limit set or
	// reset again in the same second starts a window of its own, which
	// a request in flight in the one before doesn't hold (#6082)
	since int64
	scope string // the limit's models (access.Limit.Scope), "" for the whole key
}

func windowOf(keyID string, start time.Time, l *access.Limit) window {
	var since int64
	if !l.Since.IsZero() {
		since = l.Since.UnixNano()
	}
	return window{slot(keyID), start.Unix(), since, l.Scope()}
}

var state = struct {
	sync.Mutex
	sums map[string][]*sums // by usage.Path() and key, one a window its limits count in
	held map[window]*held
}{sums: map[string][]*sums{}, held: map[window]*held{}}

func slot(keyID string) string { return usage.Path() + "\x00" + keyID }

// counts reports whether r is a call a key's budget counts.
// A call an app reported itself (#1874) never counts: it didn't go through
// magpie, and may be a backfill of calls long past. Nor does an MCP tool
// call (usage.SourceMCP): the model requests it made are calls of their own.
func counts(r usage.Record) bool {
	return !r.IsRejected() && !r.IsReported() && !r.IsProbe() && r.Computer == ""
}

// sumsFor is keyID's sums for each of its limits ls, in the window each
// starts at starts, read from usage.jsonl the first time; those of
// windows no limit counts in now are let go. A window two limits of the
// same models share (a day and a week on a Monday, a day and a month on
// the 1st) is kept once, as Append adds a call to each one kept (#2942).
// The window after each, which begins at resets, is counted from before it
// does, so that a log that can't be read then doesn't leave it unknown.
// Called with state held, after readAhead.
func sumsFor(keyID string, ls []*access.Limit, starts, resets []time.Time) []*sums {
	k := slot(keyID)
	kept := state.sums[k]
	out := make([]*sums, len(starts))
	var next []*sums
	at := func(ss []*sums, start time.Time, scope string) int {
		return slices.IndexFunc(ss, func(s *sums) bool { return s.start.Equal(start) && s.scope == scope })
	}
	for i, start := range starts {
		scope := ls[i].Scope()
		if j := at(next, start, scope); j >= 0 {
			out[i] = next[j]
			continue
		}
		j := at(kept, start, scope)
		if j >= 0 && !kept[j].own {
			out[i] = kept[j]
			next = append(next, out[i])
			continue
		}
		out[i] = read(keyID, start, ls[i])
		switch {
		case out[i].unread == nil:
			next = append(next, out[i])
		case j >= 0:
			if usage.OwnCallsSince(start) {
				out[i] = kept[j]
			}
			next = append(next, kept[j])
		}
	}
	for i, l := range ls {
		start, scope := resets[i], l.Scope()
		if start.IsZero() || l.Period == "total" || !needsLog(l) || at(next, start, scope) >= 0 {
			continue
		}
		if j := at(kept, start, scope); j >= 0 {
			next = append(next, kept[j])
		} else if start.After(time.Now()) {
			next = append(next, &sums{start: start, scope: scope, models: out[i].models, own: true})
		}
	}
	state.sums[k] = next
	return out
}

// readAhead reads the log, when a window of keyID's isn't kept, before
// state is taken: one that can't be read is tried again a moment later,
// which no other key's request waits for.
func readAhead(keyID string, ls []*access.Limit, starts []time.Time) {
	state.Lock()
	kept := state.sums[slot(keyID)]
	var missing []time.Time
	for i, l := range ls {
		if !slices.ContainsFunc(kept, func(s *sums) bool {
			return !s.own && s.start.Equal(starts[i]) && s.scope == l.Scope()
		}) {
			missing = append(missing, starts[i])
		}
	}
	state.Unlock()
	for _, start := range missing {
		usage.WholeLog(start)
	}
}

// read is what keyID's calls of l's models came to from start, unread when
// the log's calls since then can't all be read.
func read(keyID string, start time.Time, l *access.Limit) *sums {
	s := &sums{start: start, scope: l.Scope()}
	if l.Scoped() {
		s.models = l.Models
		defer provider.Hold()() // the lists names asks, once for the read
	}
	cost, names := usage.NewCoster(), newNamer()
	s.unread = usage.VisitWhole(start, func(r usage.Record) {
		// a key issued under keyID spends from its limits too
		if (r.CallerKeyID == keyID || r.CallerIssuerID == keyID) && counts(r) && !r.Time.Before(start) && s.counts(r, names) {
			r = r.WithEstimates()
			c, ok := cost(r)
			s.add(r, c, ok)
		}
	})
	return s
}

// Forget drops what is kept in memory, as a restart would.
func Forget() {
	state.Lock()
	defer state.Unlock()
	state.sums = map[string][]*sums{}
	state.held = map[window]*held{}
	kept.Lock()
	clear(kept.of)
	kept.Unlock()
}

// Append writes rec to usage.jsonl and, for a key's call, counts it
// against the key's window. The two happen together so a window read from
// the file meanwhile counts the call once.
func Append(rec usage.Record) { AppendWith(rec, usage.Extra{}) }

// AppendWith is Append for a row with an Extra to tell on its line
// (usage.AppendWith).
func AppendWith(rec usage.Record, x usage.Extra) {
	if rec.CallerKeyID == "" {
		usage.AppendWith(rec, x)
		return
	}
	names := newNamer()
	if countsSome(rec.CallerKeyID, rec.CallerIssuerID) {
		names(rec) // before the lock: it may read the provider's lists
	}
	state.Lock()
	defer state.Unlock()
	if rec.Time.IsZero() {
		rec.Time = time.Now()
	}
	usage.AppendWith(rec, x)
	if !counts(rec) {
		return
	}
	rec = rec.WithEstimates()
	var cost func(usage.Record) (float64, bool)
	// the call counts for its key, and for the key that one was issued under
	for _, id := range []string{rec.CallerKeyID, rec.CallerIssuerID} {
		kept := state.sums[slot(id)]
		if id == "" || len(kept) == 0 {
			continue
		}
		if cost == nil {
			cost = usage.NewCoster()
		}
		c, ok := cost(rec)
		for _, s := range kept {
			if !rec.Time.Before(s.start) && s.counts(rec, names) {
				s.add(rec, c, ok)
			}
		}
	}
}

// countsSome says a limit of some models is counted now for one of keys.
func countsSome(keys ...string) bool {
	state.Lock()
	defer state.Unlock()
	return slices.ContainsFunc(keys, func(id string) bool {
		return id != "" && slices.ContainsFunc(state.sums[slot(id)], func(s *sums) bool { return s.scope != "" })
	})
}

// Status is a key's limit and what it has used of it.
type Status struct {
	Period string `json:"period"`
	// Days is a "days" period's cycle, Hours an "hours" one's
	Days  int `json:"days,omitempty"`
	Hours int `json:"hours,omitempty"`
	// Monthly is a "month" limit's own reset, nil for the 1st's
	Monthly  *access.MonthlyReset `json:"monthly,omitempty"`
	Start    time.Time            `json:"start"`
	Reset    time.Time            `json:"reset"`
	Calls    int                  `json:"calls"`
	Tokens   int64                `json:"tokens"`
	Cost     float64              `json:"cost"`
	Unpriced int                  `json:"unpriced,omitempty"`
	// InFlight requests, and the tokens and cost they are reserved at
	InFlight     int     `json:"inFlight,omitempty"`
	Reserved     int64   `json:"reserved,omitempty"`
	ReservedCost float64 `json:"reservedCost,omitempty"`
	TokenLimit   int64   `json:"tokenLimit,omitempty"`
	CostLimit    float64 `json:"costLimit,omitempty"`
	CacheReads   bool    `json:"cacheReads,omitempty"`
	// Models are the models the limit counts, none for the whole key
	Models []string `json:"models,omitempty"`
	// TokensLeft and CostLeft are what is left of each cap, 0 at most
	TokensLeft int64   `json:"tokensLeft"`
	CostLeft   float64 `json:"costLeft"`
	// Spent: the key is refused until Reset
	Spent bool `json:"spent"`
	// Unread is why what the key has used isn't known, the usage log being
	// there and not readable: Calls, Tokens and Cost say nothing, and the
	// key is refused until the log can be read. That isn't Spent, which a
	// magpie that has this one as a remote takes to last until Reset.
	Unread string `json:"unread,omitempty"`
	// UnreadFile is which file it is of, for this magpie's own pages; the
	// key's holder isn't told
	UnreadFile *provider.UnreadFile `json:"unreadFile,omitempty"`
	// Issuer: this status in /v1/magpie/limit's limits is from the key's
	// issuer, not the key's own limits (#10948).
	Issuer bool `json:"issuer,omitempty"`
	// Account and AccountWindow are an "account" limit's window
	// (access.Limit); ResetUnknown says its reset isn't known now, and
	// Reset is zero.
	Account       string `json:"account,omitempty"`
	AccountWindow string `json:"accountWindow,omitempty"`
	ResetUnknown  bool   `json:"resetUnknown,omitempty"`
	// UsedPct is an "account" limit's stop (access.Limit.UsedPct);
	// AccountUsed is how much of the account's window is used, in
	// percent, as last read, and AccountUsedUnknown says there is no such
	// reading now. Stopped: the key is refused for the stop, its share
	// reached or not known.
	UsedPct            int     `json:"usedPct,omitempty"`
	AccountUsed        float64 `json:"accountUsed,omitempty"`
	AccountUsedUnknown bool    `json:"accountUsedUnknown,omitempty"`
	Stopped            bool    `json:"stopped,omitempty"`
}

// unknownRetry is how long a client refused by a limit whose reset isn't
// known is told to wait: the accounts are read again meanwhile.
const unknownRetry = 5 * time.Minute

// unknownUsedRetry is how long a client refused by a stop whose share
// isn't known is told to wait: the accounts are read again at once, and
// at most once a minute (provider.AccountWindowUsed).
const unknownUsedRetry = time.Minute

// unreadRetry is how long a client refused because the usage log can't be
// read is told to wait: it is read again meanwhile (usage.WholeLog).
const unreadRetry = time.Minute

// HeldRetry is how long a client refused for its key's requests in flight
// alone is told to wait: each ends in seconds to minutes, and leaves what it
// held and didn't use.
const HeldRetry = 5 * time.Second

// share is an account window's used share as a limit with a stop reads it.
type share struct {
	used  float64
	known bool
}

// stopped: l's stop holds the key at u, its share reached or not known.
func stopped(l *access.Limit, u share) bool {
	return l.UsedPct > 0 && (!u.known || u.used >= float64(l.UsedPct))
}

// shareOf is the share l's stop reads at now; none for a limit without
// one. It reads the account's last reading, so it is asked before state
// is held.
func shareOf(l *access.Limit, now time.Time) share {
	if l.UsedPct <= 0 {
		return share{}
	}
	used, _, known := provider.AccountWindowUsed(l.Account, l.AccountWindow, float64(l.UsedPct), now)
	return share{used: used, known: known}
}

// resetsLater: a reset of a resets after b's; an unknown one (zero)
// after every known one.
func resetsLater(a, b time.Time) bool {
	if a.IsZero() || b.IsZero() {
		return a.IsZero() && !b.IsZero()
	}
	return a.After(b)
}

// windowsAt is each of ls's window at now, and the share its stop reads.
// An account's window reads the account's last reading, so it is asked
// before state is held.
func windowsAt(ls []*access.Limit, now time.Time) (starts, resets []time.Time, shares []share) {
	starts = make([]time.Time, len(ls))
	resets = make([]time.Time, len(ls))
	shares = make([]share, len(ls))
	for i, l := range ls {
		starts[i], resets[i] = l.Window(now)
		shares[i] = shareOf(l, now)
	}
	return starts, resets, shares
}

func status(keyID string, l *access.Limit, s *sums, h *held, reset time.Time, u share) Status {
	st := Status{Period: l.Period, Days: l.Days, Hours: l.Hours, Monthly: l.Monthly, Start: s.start, Reset: reset, Calls: s.calls, Tokens: s.tokens(l), Cost: s.cost, Unpriced: s.unpriced,
		TokenLimit: l.Tokens, CostLimit: l.Cost, CacheReads: l.CacheReads, Models: l.Models,
		Account: l.Account, AccountWindow: l.AccountWindow, ResetUnknown: reset.IsZero()}
	if l.UsedPct > 0 {
		st.UsedPct, st.AccountUsed, st.AccountUsedUnknown = l.UsedPct, u.used, !u.known
		st.Stopped = stopped(l, u)
		st.Spent = st.Stopped
	}
	if h != nil {
		st.InFlight, st.Reserved, st.ReservedCost = h.n, h.tokens, h.cost
	}
	if s.unread != nil && needsLog(l) {
		st.Unread, st.UnreadFile = s.unread.Error(), usage.UnreadFileOf(s.unread)
		return st
	}
	if l.Tokens > 0 {
		st.TokensLeft = max(l.Tokens-st.Tokens, 0)
		st.Spent = st.Spent || st.Tokens >= l.Tokens
	}
	if l.Cost > 0 {
		st.CostLeft = max(l.Cost-st.Cost, 0)
		st.Spent = st.Spent || st.Cost >= l.Cost
	}
	return st
}

// Of is key k's status now of its first limit, nil when it has no limit.
// It reads the file afresh rather than the gateway's sums, so it is right
// for a gateway served by another process too.
func Of(k access.Key, now time.Time) *Status {
	all := All(k, now)
	if len(all) == 0 {
		return nil
	}
	return &all[0]
}

// All is key k's status now of each of its limits (#2227), in the
// order k keeps them; none for a key with no limit. A window two
// limits share is read once.
func All(k access.Key, now time.Time) []Status {
	return AllOf([]access.Key{k}, now)[0]
}

// HolderLimits reads both keys at the same instant. The holder can see
// the windows, but never the owner's account or a path to the ledger.
func HolderLimits(who access.Identity, now time.Time) (all, issuer []Status) {
	if !who.Limited() {
		return []Status{}, nil
	}
	key := func(id access.Identity) access.Key {
		return access.Key{ID: id.KeyID, Name: id.KeyName, Limit: id.Limit, More: id.More}
	}
	keys := []access.Key{key(who)}
	if who.Issuer != nil && len(who.Issuer.Limits()) != 0 {
		keys = append(keys, key(*who.Issuer))
	}
	byKey := AllOf(keys, now)
	for _, limits := range byKey {
		for i := range limits {
			limits[i].Account, limits[i].UnreadFile = "", nil
			if limits[i].Unread != "" {
				limits[i].Unread = usage.LogUnreadable
			}
		}
	}
	all = byKey[0]
	if len(byKey) > 1 {
		issuer = byKey[1]
		for _, st := range issuer {
			st.Issuer = true
			all = append(all, st)
		}
	}
	return all, issuer
}

// AllOf is All for each of keys, in their order, from one pass over the
// ledger, and from what the last pass counted: the Gateway page asked for
// every key's limits and read a month of the log again for each window of
// each key, on every poll, which timed out behind a proxy for a user with
// 12,000 calls a day (aiandcloud on X). A window's full blocks of the log
// are counted once and kept (usage.VisitFrom); each call counts the rows
// after them. The gateway's own count (sumsFor) is the one a limit is
// held by, and still reads the file on its own.
func AllOf(keys []access.Key, now time.Time) [][]Status {
	lists := make([][]*access.Limit, len(keys))
	for i, k := range keys {
		lists[i] = k.Limits()
	}
	return statusesOf(keys, lists, now)
}

// Spend is what a key has used in a window, its limits or none: its
// calls, their tokens as a limit counts them (uncached input, output and
// cache writes) and their estimated cost at the Usage page's prices, with
// how many calls had no known price and aren't in it.
type Spend struct {
	Calls    int     `json:"calls"`
	Tokens   int64   `json:"tokens"`
	Cost     float64 `json:"cost"`
	Unpriced int     `json:"unpriced,omitempty"`
}

// Spending is what a key has used today, this month and in all, as the
// Gateway page shows it under every key (CorrectRoad on X: each key's
// spend in dollars, as sub2api shows it, with no limit set). The calls
// are those a limit counts: the key's own, and those of keys issued
// under it.
type Spending struct {
	Today Spend `json:"today"`
	Month Spend `json:"month"`
	Total Spend `json:"total"`
}

// spendWindows are Spending's windows as limits with no cap: today and
// this month in the system time zone, and from the first call on.
var spendWindows = []*access.Limit{{Period: "day"}, {Period: "month"}, {Period: "total"}}

// AllWithSpend is AllOf, and each key's Spending, from the same pass
// over the ledger; a window a limit shares with one of Spending's (a day
// limit never reset) is counted once.
func AllWithSpend(keys []access.Key, now time.Time) ([][]Status, []Spending) {
	lists := make([][]*access.Limit, len(keys))
	for i, k := range keys {
		lists[i] = append(k.Limits(), spendWindows...)
	}
	all := statusesOf(keys, lists, now)
	spend := make([]Spending, len(keys))
	of := func(st Status) Spend {
		return Spend{Calls: st.Calls, Tokens: st.Tokens, Cost: st.Cost, Unpriced: st.Unpriced}
	}
	for i := range all {
		n := len(all[i]) - len(spendWindows)
		w := all[i][n:]
		spend[i] = Spending{Today: of(w[0]), Month: of(w[1]), Total: of(w[2])}
		if all[i] = all[i][:n:n]; n == 0 {
			all[i] = nil // as AllOf has none
		}
	}
	return all, spend
}

// statusesOf is each key's status of each of lists' limits, lists[i]
// being keys[i]'s, from one pass over the ledger (AllOf).
func statusesOf(keys []access.Key, lists [][]*access.Limit, now time.Time) [][]Status {
	type want struct {
		w      window
		prefix sums // the full blocks' rows
		cur    usage.Cursor
		total  *sums // and the rows after them
	}
	out := make([][]Status, len(keys))
	wants := make([][]*want, len(keys))
	resets := make([][]time.Time, len(keys))
	shares := make([][]share, len(keys))
	byKey := map[string][]*want{} // by the key a call is recorded under, or issued under
	var all []*want
	for i, k := range keys {
		seen := map[window]*want{}
		for _, l := range lists[i] {
			start, reset := l.Window(now)
			resets[i] = append(resets[i], reset)
			shares[i] = append(shares[i], shareOf(l, now))
			w := windowOf(k.ID, start, l)
			x := seen[w]
			if x == nil {
				x = &want{w: w}
				x.prefix = sums{start: start, scope: l.Scope()}
				if l.Scoped() {
					x.prefix.models = l.Models
				}
				kept.Lock()
				// window keys a start by its second: what was kept can
				// be of another start in that second (an account's
				// window read again)
				if e, ok := kept.of[w]; ok && e.prefix.start.Equal(start) {
					x.prefix, x.cur = e.prefix, e.cur
				}
				kept.Unlock()
				seen[w] = x
				byKey[k.ID] = append(byKey[k.ID], x)
				all = append(all, x)
			}
			wants[i] = append(wants[i], x)
		}
	}
	// what is kept is let go past a bound, but never below this pass's
	// own windows: three a key for its Spending, and a list of hundreds
	// of keys would let go each pass and read the log from its first call
	// on every poll
	keep := max(1024, 2*len(all))
	if len(all) > 0 {
		cost, names := usage.NewCoster(), newNamer()
		// the windows that stopped at the same place read together
		for len(all) > 0 {
			cur := all[0].cur
			var group, rest []*want
			for _, x := range all {
				if x.cur == cur {
					group = append(group, x)
				} else {
					rest = append(rest, x)
				}
			}
			all = rest
			since := group[0].prefix.start
			for _, x := range group {
				if x.prefix.start.Before(since) {
					since = x.prefix.start
				}
			}
			inGroup := make(map[*want]bool, len(group))
			for _, x := range group {
				inGroup[x] = true
			}
			ofGroup := map[string][]*want{}
			for id, ws := range byKey {
				for _, x := range ws {
					if inGroup[x] {
						ofGroup[id] = append(ofGroup[id], x)
					}
				}
			}
			count := func(into func(*want) *sums) func(usage.Record) {
				return func(r usage.Record) {
					ws := ofGroup[r.CallerKeyID]
					if r.CallerIssuerID != "" && r.CallerIssuerID != r.CallerKeyID {
						ws = append(slices.Clone(ws), ofGroup[r.CallerIssuerID]...)
					}
					if len(ws) == 0 || !counts(r) {
						return
					}
					r = r.WithEstimates()
					var c float64
					var ok, priced bool
					for _, x := range ws {
						// a key issued under keyID spends from its limits too
						if s := into(x); !r.Time.Before(s.start) && s.counts(r, names) {
							if !priced {
								c, ok = cost(r)
								priced = true
							}
							s.add(r, c, ok)
						}
					}
				}
			}
			next := usage.VisitFrom(since, cur,
				func() {
					for _, x := range group {
						x.prefix = sums{start: x.prefix.start, scope: x.prefix.scope, models: x.prefix.models}
					}
				},
				count(func(x *want) *sums { return &x.prefix }),
				count(func(x *want) *sums {
					if x.total == nil {
						c := x.prefix
						x.total = &c
					}
					return x.total
				}))
			for _, x := range group {
				x.cur = next
				if x.total == nil {
					c := x.prefix
					x.total = &c
				}
				kept.Lock()
				if len(kept.of) > keep {
					clear(kept.of)
				}
				kept.of[x.w] = keptSums{prefix: x.prefix, cur: next}
				kept.Unlock()
			}
		}
	}
	// a cap is held to every call of its window, so its status says no
	// less: of a log that can't be read whole, not the part that could be
	unread := map[*want]*usage.LogFault{}
	if slices.ContainsFunc(lists, func(ls []*access.Limit) bool { return slices.ContainsFunc(ls, needsLog) }) && usage.WholeLog(time.Time{}) != nil {
		for i, k := range keys {
			for j, l := range lists[i] {
				x := wants[i][j]
				if _, asked := unread[x]; asked || !needsLog(l) {
					continue
				}
				// read past a part that has no call of the window
				s := read(k.ID, x.total.start, l)
				if unread[x] = s.unread; s.unread == nil {
					x.total = s
				}
			}
		}
	}
	state.Lock()
	defer state.Unlock()
	for i, k := range keys {
		for j, l := range lists[i] {
			x := wants[i][j]
			total := x.total
			if why := unread[x]; why != nil && needsLog(l) {
				total = heldTo(k.ID, l, total, why)
			}
			out[i] = append(out[i], status(k.ID, l, total, state.held[x.w], resets[i][j], shares[i][j]))
		}
	}
	return out
}

// heldTo is what l of keyID's is held to in part's window while the log
// can't be read, for why: the sum the gateway of this process keeps, or
// none. Called with state held.
func heldTo(keyID string, l *access.Limit, part *sums, why *usage.LogFault) *sums {
	for _, s := range state.sums[slot(keyID)] {
		if s.start.Equal(part.start) && s.scope == l.Scope() && (!s.own || usage.OwnCallsSince(s.start)) {
			return s
		}
	}
	return &sums{start: part.start, scope: part.scope, models: part.models, unread: why}
}

// kept is what AllOf counted of each window's full blocks of the log.
var kept = struct {
	sync.Mutex
	of map[window]keptSums
}{of: map[window]keptSums{}}

type keptSums struct {
	prefix sums
	cur    usage.Cursor
}

// Binding is the one of a key's statuses that holds it most: of those
// spent, the one that resets last, as the key is refused until then;
// else one that can't be checked, which refuses it too (Status.Unread);
// else the one with the most of a cap used. Nil for none. A limit of
// some models holds the key only when it has no limit of the whole key:
// one spent leaves the key's other models served, and a magpie using this
// one as a remote reads this one as the key's.
func Binding(all []Status) *Status {
	whole := slices.ContainsFunc(all, func(st Status) bool { return len(st.Models) == 0 })
	var b *Status
	for i := range all {
		st := &all[i]
		switch {
		case whole && len(st.Models) > 0:
		case b == nil:
			b = st
		case st.Spent != b.Spent:
			if st.Spent {
				b = st
			}
		case st.Spent:
			if resetsLater(st.Reset, b.Reset) {
				b = st
			}
		case (st.Unread != "") != (b.Unread != ""):
			if st.Unread != "" {
				b = st
			}
		case st.share() > b.share():
			b = st
		}
	}
	return b
}

// share is how much of its fuller cap st has used, 0 to 1 and over.
func (st *Status) share() float64 {
	var f float64
	if st.TokenLimit > 0 {
		f = float64(st.Tokens) / float64(st.TokenLimit)
	}
	if st.CostLimit > 0 {
		f = max(f, st.Cost/st.CostLimit)
	}
	if st.UsedPct > 0 {
		f = max(f, st.AccountUsed/float64(st.UsedPct))
	}
	return f
}

// Refusal is why a key's request was turned away.
type Refusal struct {
	Status
	Key string
}

func (r *Refusal) WholeKey() bool { return len(r.Models) == 0 }

// unread: r is of a limit that can't be checked, the usage log not being
// readable, and not of one that is spent.
func (r *Refusal) unread() bool { return r.Unread != "" && !r.Spent }

// Held: r is of a limit with something left, all of it held by the key's
// requests in flight.
func (r *Refusal) Held() bool { return r.Unread == "" && !r.Spent }

// capped: what the key used has reached a cap of r's limit.
func (r *Refusal) capped() bool {
	return r.TokenLimit > 0 && r.Tokens >= r.TokenLimit || r.CostLimit > 0 && r.Cost >= r.CostLimit
}

// before: r is said rather than o, both being why a request is turned
// away. One spent is said before one that can't be checked or is held,
// which may be over in a minute; of two alike the one that resets last, as
// the request is refused until then.
func (r *Refusal) before(o *Refusal) bool {
	if o == nil || r.Spent != o.Spent {
		return o == nil || r.Spent
	}
	return resetsLater(r.Reset, o.Reset)
}

// Error says it as a client is told: the key, what it used of which
// cap, and when it resets. A usage log that can't be read isn't said where,
// the client being anyone given the key; magpie's log says it.
func (r *Refusal) Error() string {
	if r.unread() {
		on := ""
		if len(r.Models) > 0 {
			on = " on " + strings.Join(r.Models, ", ")
		}
		return fmt.Sprintf("MegaPie gateway key %q has a limit%s that MegaPie can't check now, as %s; it is read again, try again in a minute", r.Key, on, usage.LogUnreadable)
	}
	if r.Stopped && !r.capped() {
		on := ""
		if len(r.Models) > 0 {
			on = " on " + strings.Join(r.Models, ", ")
		}
		if r.AccountUsedUnknown {
			return fmt.Sprintf("MegaPie gateway key %q stops%s at %d%% used of the %s window of %s, and MegaPie can't read how much of that window is used now; it is read again, try again in a minute",
				r.Key, on, r.UsedPct, r.AccountWindow, r.Account)
		}
		when := "it resets when that window does"
		if !r.Reset.IsZero() {
			when = "it resets at " + r.Reset.Format("2006-01-02 15:04 MST")
		}
		return fmt.Sprintf("MegaPie gateway key %q stops%s at %d%% used of the %s window of %s, which is %.0f%% used; %s",
			r.Key, on, r.UsedPct, r.AccountWindow, r.Account, r.AccountUsed, when)
	}
	what := ""
	if r.TokenLimit > 0 && (r.Tokens >= r.TokenLimit || r.Held() && r.Tokens+r.Reserved >= r.TokenLimit) {
		counted := "input, output and cache-write tokens"
		if r.CacheReads {
			counted = "input, output and cache tokens"
		}
		what = fmt.Sprintf("%d of its %d %s", r.Tokens, r.TokenLimit, counted)
	} else {
		what = fmt.Sprintf("$%.2f of its $%.2f estimated cost", r.Cost, r.CostLimit)
	}
	on := ""
	if len(r.Models) > 0 {
		on = " on " + strings.Join(r.Models, ", ")
	}
	if r.Held() {
		return fmt.Sprintf("MegaPie gateway key %q has used %s%s, and its requests in flight (%d) hold the rest; try again when they end", r.Key, what, on, r.InFlight)
	}
	if r.Period == "total" {
		return fmt.Sprintf("MegaPie gateway key %q has used %s%s of its total limit; it stays refused until the limit is reset or raised", r.Key, what, on)
	}
	if r.Period == "account" && r.Reset.IsZero() {
		return fmt.Sprintf("MegaPie gateway key %q has used %s%s for this %s window of %s; it resets when that window does, which MegaPie can't read now",
			r.Key, what, on, r.AccountWindow, r.Account)
	}
	if r.Period == "account" {
		return fmt.Sprintf("MegaPie gateway key %q has used %s%s for this %s window of %s; it resets at %s",
			r.Key, what, on, r.AccountWindow, r.Account, r.Reset.Format("2006-01-02 15:04 MST"))
	}
	return fmt.Sprintf("MegaPie gateway key %q has used %s%s for this %s; it resets at %s",
		r.Key, what, on, (&access.Limit{Period: r.Period, Days: r.Days, Hours: r.Hours}).Per(), r.Reset.Format("2006-01-02 15:04 MST"))
}

// RetryAfter is how long until the window resets, in whole seconds;
// five minutes when that isn't known (unknownRetry).
func (r *Refusal) RetryAfter(now time.Time) int {
	if r.Held() {
		return int(HeldRetry / time.Second)
	}
	if r.unread() {
		return int(unreadRetry / time.Second)
	}
	if r.unknownShare() {
		return int(unknownUsedRetry / time.Second)
	}
	if r.Reset.IsZero() {
		return int(unknownRetry / time.Second)
	}
	return max(int(r.Reset.Sub(now).Seconds()+0.999), 1)
}

// ResetAt is when the window resets; when that isn't known, when to ask
// again (unknownRetry from now).
func (r *Refusal) ResetAt() time.Time {
	if r.Held() {
		return time.Now().Add(HeldRetry)
	}
	if r.unread() {
		return time.Now().Add(unreadRetry)
	}
	if r.unknownShare() {
		return time.Now().Add(unknownUsedRetry)
	}
	if r.Reset.IsZero() {
		return time.Now().Add(unknownRetry)
	}
	return r.Reset
}

// unknownShare: r is a stop's whose share isn't known, and no cap of its
// limit is spent besides.
func (r *Refusal) unknownShare() bool {
	return r.Stopped && r.AccountUsedUnknown && !r.capped()
}

// Limiter is Reserve as the gateway's budget point asks it
// (gwbudget.Limiter); plugins/gateway serves it.
type Limiter struct{}

func (Limiter) Reserve(who access.Identity, body, reply int64, model string, now time.Time) (func(), []access.SpentScope, gwbudget.Refusal) {
	release, spent, refused := Reserve(who, body, reply, model, now)
	if refused != nil {
		return nil, nil, refused
	}
	return release, spent, nil
}

func (Limiter) Spent(who access.Identity, now time.Time) []access.SpentScope { return Spent(who, now) }

// Reserve lets a request of who's in, holding a reservation for it until
// the release it returns is called, or refuses it. body is the request's
// size in bytes (-1 unknown), reply the most tokens it asks its reply to
// hold (0 when it doesn't say) and model the model it named, for what it is
// expected to come to (Expect).
func Reserve(who access.Identity, body, reply int64, model string, now time.Time) (release func(), spent []access.SpentScope, refused *Refusal) {
	req := &charge{model, Expect(who.KeyID, model, body, reply, now)}
	own, spent, refused := check(who, req, now)
	if refused != nil || who.Issuer == nil {
		return own, spent, refused
	}
	up, other, refused := check(*who.Issuer, req, now)
	if refused != nil {
		own()
		return nil, nil, refused
	}
	return func() { own(); up() }, append(spent, other...), nil
}

type charge struct {
	model string
	Expected
}

// check reads all limits under one lock so a request never sees its
// own hold as an exhausted model. A nil charge only reads model limits.
func check(who access.Identity, req *charge, now time.Time) (release func(), spent []access.SpentScope, refused *Refusal) {
	ls := who.Limits()
	scoped := slices.ContainsFunc(ls, (*access.Limit).Scoped)
	if who.KeyID == "" || len(ls) == 0 || req == nil && !scoped {
		return func() {}, nil, nil
	}
	starts, resets, shares := windowsAt(ls, now)
	var served provider.CountedNames
	if req != nil && scoped {
		served = servedAs(req.model)
	}
	readAhead(who.KeyID, ls, starts)
	state.Lock()
	defer state.Unlock()
	ss := sumsFor(who.KeyID, ls, starts, resets)
	type hold struct {
		k    window
		h    *held
		cost float64
	}
	var holds []hold
	for i, l := range ls {
		applies := req != nil && (!l.Scoped() || access.Counts(l.Models, served))
		if req == nil && !l.Scoped() {
			continue
		}
		k := windowOf(who.KeyID, starts[i], l)
		s, h := ss[i], state.held[k]
		var ht int64
		var hc float64
		if h != nil {
			ht, hc = h.tokens, h.cost
		}
		if refuses(l, s, ht, hc, shares[i]) {
			r := &Refusal{Status: status(who.KeyID, l, s, h, resets[i], shares[i]), Key: who.KeyName}
			if !applies {
				spent = append(spent, access.SpentScope{Models: s.models, Reset: r.ResetAt(), Why: r.Error()})
			} else if r.before(refused) {
				refused = r
			}
			continue
		}
		if !applies {
			continue
		}
		// Multiple limits may count the same window (#2942).
		j := slices.IndexFunc(holds, func(x hold) bool { return x.k == k })
		if j < 0 {
			holds = append(holds, hold{k: k})
			j = len(holds) - 1
		}
		if l.Cost > 0 {
			holds[j].cost = req.USD
		}
	}
	if refused != nil {
		return nil, nil, refused
	}
	if len(holds) == 0 {
		return func() {}, spent, nil
	}
	for i := range holds {
		x := &holds[i]
		x.h = state.held[x.k]
		if x.h == nil {
			x.h = &held{}
			state.held[x.k] = x.h
		}
		x.h.n++
		x.h.tokens += req.Tokens
		x.h.cost += x.cost
	}
	once := sync.Once{}
	return func() {
		once.Do(func() {
			state.Lock()
			defer state.Unlock()
			for _, x := range holds {
				x.h.n--
				x.h.tokens -= req.Tokens
				x.h.cost -= x.cost
				if x.h.n == 0 && state.held[x.k] == x.h {
					delete(state.held, x.k)
				}
			}
		})
	}, spent, nil
}

// refuses says l lets no request in, its calls having come to s, with ht
// tokens and hc dollars held for those in flight: a cap reached or not
// checkable, or its stop.
func refuses(l *access.Limit, s *sums, ht int64, hc float64, u share) bool {
	return s.unread != nil && needsLog(l) || l.Tokens > 0 && s.tokens(l)+ht >= l.Tokens || l.Cost > 0 && s.cost+hc >= l.Cost || stopped(l, u)
}

// servedAs is the ids of the model that would answer a request for model:
// none for a routing group, an auto/ model or a name magpie doesn't serve,
// whose models routing decides.
func servedAs(model string) provider.CountedNames {
	var none provider.CountedNames
	model = named(model)
	if model == "" || provider.IsGroupRef(model) {
		return none
	}
	if _, ok := provider.GroupFor(model); ok {
		return none
	}
	p, m, ok := provider.Resolve(model)
	if !ok {
		return none
	}
	return p.CountedAs(m)
}

// Spent is who's limits of some models that have nothing left now, or
// can't be checked while the usage log can't be read, its own key's and
// the one it was issued under's: the gateway leaves their models out of
// every route's candidates for the request (access.Identity.Spent), each
// said with the refusal a request naming one is told.
func Spent(who access.Identity, now time.Time) []access.SpentScope {
	_, spent, _ := check(who, nil, now)
	if who.Issuer != nil {
		_, other, _ := check(*who.Issuer, nil, now)
		spent = append(spent, other...)
	}
	return spent
}
