package provider

import (
	"time"
)

// renameBehind spells each member of BehindAt as to spells it now, those
// it gives "" dropped.
func (g *Group) renameBehind(to func(string) string) {
	behind := g.BehindAt
	g.BehindAt = nil
	for m, at := range behind {
		if m = to(m); m == "" || !at.After(g.BehindAt[m]) {
			continue
		}
		if g.BehindAt == nil {
			g.BehindAt = map[string]time.Time{}
		}
		g.BehindAt[m] = at
	}
}

// renamedCaps is caps with each member as to spells it now, those it
// gives "" dropped; nil when none is left.
func renamedCaps(caps map[string]int, to func(string) string) map[string]int {
	var out map[string]int
	for m, n := range caps {
		if m = to(m); m == "" {
			continue
		}
		if out == nil {
			out = map[string]int{}
		}
		out[m] = max(out[m], n)
	}
	return out
}
