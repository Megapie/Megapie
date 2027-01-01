package gateway

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/yetone/magpie/internal/provider"
)

// A candidate is 2.3 KB, a Weighed 1 KB and a provider 2 KB, and Go gives
// every variable of such a type, and every value handed to an inlined
// function, a place of its own in its function's stack frame for as long as
// the function runs. serve runs as long as its request, so what it only
// looks at, or needs in a rare branch, is read in place by the functions
// here. TestARequestsStackIsMadeOnce says when it outgrows its stack again.

// someOf reports whether f holds for one of s, each looked at in place.
func someOf[T any](s []T, f func(*T) bool) bool {
	for i := range s {
		if f(&s[i]) {
			return true
		}
	}
	return false
}

// anyOpen reports whether one of left was left out for something else than
// being barred, held, capped, or in another's stead.
func anyOpen(left []Weighed) bool {
	return someOf(left, func(w *Weighed) bool { return !w.Barred && !w.Held && w.Capped == 0 && !w.StandIn })
}

// alone is a list of c only.
//
//go:noinline
func (c *candidate) alone() []candidate { return []candidate{*c} }

// imageInput is the image support of this candidate alone.
//
//go:noinline
func (c *candidate) imageInput() *bool {
	if e := provider.ServedModels().Lookup(c.p.ID, c.model); e != nil {
		return e.ImageInput
	}
	return nil
}

// movedTo is cands with c, which stands at from, put at to, ahead of the
// one there. c may be another copy than cands[from], as serve's is once it
// was given its provider's new address; cands itself stays as it is.
//
//go:noinline
func movedTo(cands []candidate, from, to int, c *candidate) []candidate {
	return slices.Insert(slices.Delete(slices.Clone(cands), from, from+1), to, *c)
}

// switchedOffOf is what is said of model when asked's provider is switched
// off (provider.SwitchedOff).
//
//go:noinline
func switchedOffOf(asked, model string) (string, bool) {
	if p, ok := provider.SwitchedOff(asked); ok {
		return switchedOff(p, model), true
	}
	return "", false
}

// disabledGroupOf is what is said of model when the group asked for is
// switched off (provider.DisabledGroup).
//
//go:noinline
func disabledGroupOf(asked, model string) (string, bool) {
	if g, ok := provider.DisabledGroup(asked); ok {
		return groupOff(&g, model), true
	}
	return "", false
}

func groupOff(g *provider.Group, model string) string {
	if g.Incompatible {
		return fmt.Sprintf("the routing group %s is one MegaPie no longer routes, so %q is not served: a group is one model at several providers. Pick a model, or a group of one, in its place", g.Name, model)
	}
	return fmt.Sprintf("the routing group %s is switched off in MegaPie, so %q is not served; switch it on from MegaPie's Routing groups page to use it", g.Name, model)
}

// decidesOnly is what is said of asked when it is a group of decision
// models, which answers System One only.
//
//go:noinline
func decidesOnly(asked string) (string, bool) {
	if g, _, ok := provider.FindGroup(asked); ok && g.Decides() {
		return decisionGroupRefused(g), true
	}
	return "", false
}

// logTurnedAway logs the usage row of a request turned away before any
// provider was asked: the ledger says it failed and why.
//
//go:noinline
func logTurnedAway(r *http.Request, call *Call, model, operation string) {
	rec := call.usageRecord(usageTarget{provider: call.Provider, model: model}, 0)
	rec.Rejected, rec.Endpoint, rec.Operation = true, endpointOf(r, call.From, "", provider.Provider{}, ""), operation
	withBodies(&rec, call)
	appendUsageWith(r, rec, rowExtra(r, rec))
}

// withWeighed is ws and what c stood where it did by (weighedAt).
//
//go:noinline
func withWeighed(ws []Weighed, c *candidate, p *provider.Provider, wg *weighing, fallback bool, from provider.Protocol) []Weighed {
	return append(ws, weighedAt(c, p, wg, fallback, from))
}

// claudeUnlistedTo is provider.ClaudeUnlisted into *p. Not inlined: the
// provider it gives by value was on the stack of every request.
//
//go:noinline
func claudeUnlistedTo(p *provider.Provider, asked string) (model string, ok bool) {
	*p, model, ok = provider.ClaudeUnlisted(asked)
	return model, ok
}

// indexOf is slices.IndexFunc with each asked about in place.
func indexOf[T any](s []T, f func(*T) bool) int {
	for i := range s {
		if f(&s[i]) {
			return i
		}
	}
	return -1
}

// lessThose is s less those gone says, each asked about in place: s itself
// when that is none of it, else a list of its own (nil when none is left).
func lessThose[T any](s []T, gone func(*T) bool) []T {
	at := indexOf(s, gone)
	if at < 0 {
		return slices.Clip(s)
	}
	kept := append([]T(nil), s[:at]...)
	for i := at + 1; i < len(s); i++ {
		if !gone(&s[i]) {
			kept = append(kept, s[i:i+1]...)
		}
	}
	return kept
}

// firstTo is a copy of s with the one at at first, the others after it in
// their order.
func firstTo[T any](s []T, at int) []T { return movedOne(s, at, 0) }

// movedOne is a copy of s with the one at from at to, the others round it in
// their order.
func movedOne[T any](s []T, from, to int) []T {
	out := make([]T, 0, len(s))
	for i := range s {
		if len(out) == to {
			out = append(out, s[from:from+1]...)
		}
		if i != from {
			out = append(out, s[i:i+1]...)
		}
	}
	if len(out) == to {
		out = append(out, s[from:from+1]...)
	}
	return out
}
