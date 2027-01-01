package gateway

import (
	"slices"
)

func takesEffort(c *candidate, e string) bool {
	if e == "" || c.p.Account == nil {
		return true
	}
	// the account's list names its models by the vendor's id, not one the
	// user lists one by (SetModelID)
	if levels, ok := c.p.Account.Levels(c.p.OwnModelID(c.model)); ok && !slices.Contains(levels, e) {
		return false
	}
	return true
}

// effortMate is the first of left that is another account of c's member —
// its provider and model, at its fixed effort — that may take e, or -1.
func effortMate(left []candidate, c *candidate, e string) int {
	return indexOf(left, func(x *candidate) bool {
		return x.p.Account != nil && x.p.ID == c.p.ID && x.model == c.model && x.effort == c.effort &&
			x.who() != c.who() && takesEffort(x, e)
	})
}

// askedTier is the service tier a Responses request asks for.
func askedTier(body []byte) string {
	var q struct {
		Tier string `json:"service_tier"`
	}
	decodeJSON(body, &q)
	return q.Tier
}

// takesTier says whether c's account may be asked for service tier t on
// its model: not when its own model list says which tiers the model has
// and t isn't one.
func takesTier(c *candidate, t string) bool {
	if c.p.Account == nil {
		return true
	}
	tiers, ok := c.p.Account.Tiers(c.p.OwnModelID(c.model)) // by the vendor's id, as Levels
	return !ok || slices.Contains(tiers, t)
}

// tierMate is the first of left that is another account of c's member
// whose list offers tier t on the model, or -1. Its list names the model
// by the vendor's id, as takesTier asks it: a member listed by an id the
// user gave it (SetModelID) found no mate, and went as priority on an
// account without Ultrafast while another of its accounts had it.
func tierMate(left []candidate, c *candidate, t string) int {
	return indexOf(left, func(x *candidate) bool {
		if x.p.Account == nil || x.p.ID != c.p.ID || x.model != c.model || x.effort != c.effort || x.who() == c.who() {
			return false
		}
		tiers, ok := x.p.Account.Tiers(x.p.OwnModelID(x.model))
		return ok && slices.Contains(tiers, t)
	})
}
