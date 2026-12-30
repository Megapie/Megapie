package provider

// An account's weight (rubbzha on X): a subscription routed by weight
// spreads its requests over its accounts as a provider's keys are (#841),
// each by the weight set beside it — a Max account allowing several times
// what a Pro one does takes that many requests for each the Pro one takes,
// so both are used to the end rather than the first run out mid-task. It
// is kept per account by its name in lower case (AccountWeights), as its
// other settings are; one with none weighs 1. Nothing sets one for the
// user, whatever the plan: the plans' allowances aren't told in requests.

// normalAccountWeights is the weights kept as whole and tenths as they are
// kept: keys in lower case, weights within MinWeight–MaxKeyWeight, the
// default 1 left out; nil for none.
func normalAccountWeights(whole, tenths map[string]int) (map[string]int, map[string]int) {
	if len(whole)+len(tenths) == 0 {
		return nil, nil
	}
	out := map[string]float64{}
	for u, w := range joinWeights(whole, tenths) {
		if u = accountKey(u); u != "" {
			out[u] = min(w, MaxKeyWeight)
		}
	}
	return splitWeights(out)
}
