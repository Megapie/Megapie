package gateway

// A Codex rate-limit reset spent by itself: when everyone a request could
// go to is out of their allowance, a ChatGPT account the user lets spend
// its resets, its weekly window used up, spends one and is asked again
// (provider.AutoUseCodexReset has the rules).

import (
	"slices"
)

// unhold moves the account c of a plan's left, held as it won't spend its
// credits, to its order: a reset started its windows again, and it is
// tried.
func unhold(order, left []Weighed, c *candidate) ([]Weighed, []Weighed) {
	i := slices.IndexFunc(left, func(w Weighed) bool { return w.ID == c.rest && w.NoCredits })
	if i < 0 {
		return order, left
	}
	w := left[i]
	w.Unlisted, w.Capped, w.CapBack, w.NoCredits = false, 0, nil, false
	w.CapAmount, w.CapCount, w.CapUnit = 0, 0, ""
	w.CapWindow, w.CapOwn, w.CapSpends, w.CapPace = "", false, "", false
	return append(slices.Clip(order), w), slices.Delete(slices.Clone(left), i, i+1)
}
