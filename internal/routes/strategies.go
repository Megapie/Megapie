package routes

import (
	"cmp"
	"sort"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// Shares of an allowance past which an account is kept for when the others
// can't take a request: low (in Smart and Use before expiry, of a rate cap:
// Seat.WeekLow), and all but used up — where the agent signed
// in to it is signed in to another, too (provider.SpentShare).
const (
	LowShare  = 90
	UsedShare = provider.SpentShare
)

// tier is 0 for a share with room, 1 for low, 2 for all but used up.
func tier(share float64) int {
	switch {
	case share >= UsedShare:
		return 2
	case share >= LowShare:
		return 1
	}
	return 0
}

// seatTier is tier of the seat's share used, but 0 for one set to spend
// its credits before another account (Seat.First): a window it uses up
// doesn't send its requests elsewhere (jojonas_xyz on X). One that goes on
// past its windows on a plugin's trial credits (Seat.Trial: a Kiro
// account's trial after its month) is 0 too: what is left of the window
// isn't all it has, so a group keeps it with those that have room and
// asks it before they are all used up. Credits a ChatGPT account bought
// (Seat.Credits alone) keep it with the used up unless it is First.
// Running low on its week alone (Seat.WeekLow) is 0 too: Smart and Use
// before expiry spend what is lost at the reset, and a week at 90%
// renewing today was kept for last behind one renewing tomorrow
// (ysicing_01858 on Discord). All but used up is 2 whatever the window,
// for one with nothing to go on with.
func seatTier(s Seat) int {
	if s.First {
		return 0
	}
	if s.Trial && s.Known && s.Used >= UsedShare {
		return 0
	}
	if t := tier(s.Used); t != 1 || !s.WeekLow {
		return t
	}
	return 0
}

// byLeft is how a pool's wallets go by what they have left (Seat.Left),
// as a comparison of two seats by their index: of seats whose balance is
// in one provider's one unit (Seat.LeftIn), the one with more left first;
// a seat that told none after those that did. Points and another
// vendor's points don't compare, so each kind is ordered only within the
// places its own seats take: those places are the told seats' order by
// before (nil: the pool's own order), each kind's seats are put in its
// places by what they have left, and seats of two kinds keep before's
// order between them. Before, a pool with two kinds was weighed by
// nothing (nil), and a group of several providers' accounts spent the
// small balances first (#4095, mycf_711). Nil when no seat told one.
func byLeft(seats []Seat, before func(a, b Seat) bool) func(i, j int) int {
	var told []int
	for i, s := range seats {
		if s.LeftIn != "" {
			told = append(told, i)
		}
	}
	if len(told) == 0 {
		return nil
	}
	if before != nil {
		sort.SliceStable(told, func(a, b int) bool { return before(seats[told[a]], seats[told[b]]) })
	}
	place := make([]int, len(seats))
	for i := range place {
		place[i] = len(seats) // told none: after every one that did
	}
	places := map[string][]int{}
	for p, i := range told {
		in := seats[i].LeftIn
		places[in] = append(places[in], p)
	}
	for _, ps := range places {
		ids := make([]int, len(ps))
		for k, p := range ps {
			ids[k] = told[p]
		}
		sort.SliceStable(ids, func(a, b int) bool { return seats[ids[a]].Left > seats[ids[b]].Left })
		for k, p := range ps {
			place[ids[k]] = p
		}
	}
	return func(i, j int) int { return cmp.Compare(place[i], place[j]) }
}

func identity(n int) []int {
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	return idx
}

// Smart is the default: of those with quota to spare, the one whose
// allowance renews soonest, since what it has left is lost then, while one
// renewing later keeps: the biggest window decides — the week, not the five
// hours in it — and the next one only when that renews in the same hour. A
// biggest window whose left the next can no longer let through before it
// renews (Seat.Unreached: a Volcengine Agent Plan's month two weeks out,
// with more left than two weeks hold) is passed over: what the week
// leaves is lost at its reset then, so the week decides (#5639). An
// account with no week (Claude Enterprise's five hours alone) goes by its
// five hours, so ahead of every week but one renewing sooner; a window not
// started renews its whole span from now (#576). A Codex account that
// spends a reset about to run out by itself (auto-use on, its windows used)
// renews when that is spent, if sooner: what it has left is lost there just
// the same (#718). Only holding one, or one that runs out after the week
// renews, changes nothing. Renewing in the same hours, the one whose
// credits left lapse first (Seat.Lapse) goes first: WorkBuddy's free
// accounts all renew at the month's end, but the credits each was given
// end on their own days (zhaocai_83020 on Discord). Then, of prepaid
// wallets (Seat.Left), the one with more left (#3950). Those alike stay in their order, keeping the
// vendor's prompt cache warm. Past that, whichever has the most left, and
// one all but used up only when nothing else can take it: of those, one
// under 100% first, then one that goes on on its credits (spentBefore).
// Only the windows that count the model do: Opus's own weekly allowance
// being used up leaves Sonnet alone.
//
// One not known that tells what it has left as it answers goes first,
// once: else, kept after those known, it would never answer and never be
// known (Anthropic's usage endpoint can turn magpie away for hours).
var Smart = Strategy{Order: func(_ string, seats []Seat) []int {
	left := byLeft(seats, nil)
	var fine, low, spent []int
	for i, s := range seats {
		switch seatTier(s) {
		case 2:
			spent = append(spent, i)
		case 1:
			low = append(low, i)
		default:
			fine = append(fine, i)
		}
	}
	sort.SliceStable(fine, func(i, j int) bool {
		a, b := seats[fine[i]], seats[fine[j]]
		if a.Learns != b.Learns {
			return a.Learns
		}
		// a window that can't be used up before it renews any more ranks
		// it no more: the next one does (Seat.Unreached)
		ri, rj := a.Soon[min(a.Unreached, len(a.Soon)):], b.Soon[min(b.Unreached, len(b.Soon)):]
		for k := 0; k < len(ri) || k < len(rj); k++ {
			var x, y time.Time // to the hour, so a few minutes don't reorder
			if k < len(ri) {
				x = ri[k]
			}
			if k < len(rj) {
				y = rj[k]
			}
			if c := compareHour(x, y); c != 0 {
				return c < 0
			}
		}
		if c := compareHour(a.Lapse, b.Lapse); c != 0 {
			return c < 0
		}
		return left != nil && left(fine[i], fine[j]) < 0
	})
	sort.SliceStable(low, func(i, j int) bool { return seats[low[i]].Used < seats[low[j]].Used })
	sort.SliceStable(spent, func(i, j int) bool { return spentBefore(seats[spent[i]], seats[spent[j]]) })
	return leadFirst(seats, append(append(fine, low...), spent...))
}}

// leadFirst is order with the seats of a provider set to be used first
// (Seat.Lead) ahead of the rest, each side in order's own order: a key's
// monthly credit spent before a subscription that serves the same model
// (hzh_1119 on Discord). One all but used up stays with the others that
// are, and one resting is passed over by the gateway as any is.
func leadFirst(seats []Seat, order []int) []int {
	var lead []int
	rest := order[:0]
	for _, i := range order {
		if seats[i].Lead && seatTier(seats[i]) < 2 {
			lead = append(lead, i)
		} else {
			rest = append(rest, i)
		}
	}
	if len(lead) != 0 {
		copy(order[len(lead):], rest)
		copy(order, lead)
	}
	return order
}

// spentBefore orders two seats all but used up (spentFirst), then the one
// with the most left.
func spentBefore(a, b Seat) bool {
	if c := spentFirst(a, b); c != 0 {
		return c < 0
	}
	return a.Used < b.Used
}

// spentFirst compares two seats all but used up by what they go on with.
// One still under 100% first: what it has left of its allowance costs
// nothing more, and the vendor's refusal moves the request on. Then one
// at 100% that goes on on its credits, which it spends on every request
// (a Codex account holding them answers past its allowance), and last one
// at 100% with nothing left, which is refused (#8141). Of those under
// 100%, one that would go on on its credits first, and one the user set
// to spend its credits before another account (Seat.First) is with
// those, at 100% too. 0 when alike.
func spentFirst(a, b Seat) int {
	rank := func(s Seat) int {
		switch {
		case s.First, s.Used < 100 && s.Credits:
			return 0
		case s.Used < 100:
			return 1
		case s.Credits:
			return 2
		}
		return 3
	}
	return cmp.Compare(rank(a), rank(b))
}

// Ordered tries a pool in its order: the first until it can't answer.
var Ordered = Strategy{Exact: true, Order: func(_ string, seats []Seat) []int { return identity(len(seats)) }}

var turns = struct {
	sync.Mutex
	m map[string]int // pool → requests routed in turn
}{m: map[string]int{}}

// Rotate starts each request one further along the pool.
var Rotate = Strategy{Order: func(pool string, seats []Seat) []int {
	pool, peek := peeked(pool)
	turns.Lock()
	n := turns.m[pool] % len(seats)
	if !peek {
		turns.m[pool]++
	}
	turns.Unlock()
	return append(identity(len(seats))[n:], identity(n)...)
}}

// First is the order of n with best first and the others after it in their
// order; best below 1 leaves it as it is.
func First(best, n int) []int {
	idx := identity(n)
	if best <= 0 {
		return idx
	}
	return append(append([]int{best}, idx[:best]...), idx[best+1:]...)
}

// Builtin are the routings besides Smart and their strategies, as
// plugins/rotation registers them.
var Builtin = map[string]Strategy{provider.Ordered: Ordered, provider.Rotate: Rotate}

func compareHour(a, b time.Time) int {
	x, y := a.Truncate(time.Hour), b.Truncate(time.Hour)
	switch {
	case x.Equal(y):
		return 0
	case x.IsZero():
		return 1
	case y.IsZero():
		return -1
	}
	return x.Compare(y)
}
