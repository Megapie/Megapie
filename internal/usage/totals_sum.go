package usage

// Plus adds d's calls, tokens, cost and timings to t, the way a summary
// sums its groups.
func (t *Totals) Plus(d Totals) { t.plus(&d) }
