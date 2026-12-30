package provider

import (
	"slices"
	"time"
)

// savedOver keeps in g, about to be saved over was, when the user last
// changed who answers through it: the way it routes (RoutedAt), and what
// it lists ahead of each member (BehindAt).
func (g *Group) savedOver(entries []Entry, was Group) {
	now := time.Now().UTC()
	if g.RoutedAt = was.RoutedAt; g.Routing != was.Routing {
		g.RoutedAt = now
	}
	g.BehindAt = behindAt(entries, was, *g, now)
}

// behindAt is BehindAt for g saved over was at now. A member lost ground
// when one is ahead of it that was behind it or wasn't in the group (or
// was off), or when one behind others was made the first of all. One
// added or moved after it, taken out from ahead of it, or fixed at
// another effort where it stands changes nothing for the conversation it
// answers, whose cache would be paid for again: its time stays.
func behindAt(entries []Entry, was, g Group, now time.Time) map[string]time.Time {
	before, after := was.routes(), g.routes()
	old := placedBefore(entries, before, after)
	first := putFirst(old)
	var out map[string]time.Time
	for i, m := range after {
		if old[i] < 0 {
			continue // new here: it has answered nothing
		}
		at := was.BehindAt[before[old[i]]]
		if i > 0 && first || slices.ContainsFunc(old[:i], func(o int) bool { return o < 0 || o > old[i] }) {
			at = now
		}
		if at.IsZero() {
			continue
		}
		if out == nil {
			out = map[string]time.Time{}
		}
		out[m] = at
	}
	return out
}

// placedBefore is where each of after was in before, -1 for one that
// wasn't there. A member at another effort is the one it was.
func placedBefore(entries []Entry, before, after []string) []int {
	bare := func(m string) string {
		_, account := MemberAccount(m)
		m, _ = memberEffortIn(entries, m)
		return m + AccountMark + account
	}
	old := make([]int, len(after))
	for i, m := range after {
		if old[i] = slices.Index(before, m); old[i] < 0 {
			old[i] = slices.IndexFunc(before, func(b string) bool { return !slices.Contains(after, b) && bare(b) == bare(m) })
		}
	}
	return old
}

// putFirst is whether an edit made the first member the first: it is new,
// or was behind one that is behind it now (placedBefore). One that is
// first because those ahead of it are gone was not put there.
func putFirst(old []int) bool {
	return len(old) > 0 && (old[0] < 0 || slices.ContainsFunc(old, func(o int) bool { return o >= 0 && o < old[0] }))
}

// ReroutedAt is when the user last changed, in the group root, what
// answers a conversation m is on: its routing, or what it lists ahead of m
// (BehindAt); the zero time when never.
func (m *Member) ReroutedAt(root *Group) time.Time {
	if t := root.BehindAt[m.ID]; t.After(root.RoutedAt) {
		return t
	}
	return root.RoutedAt
}
