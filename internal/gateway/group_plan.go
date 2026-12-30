package gateway

import (
	"cmp"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
)

type GroupPlan struct {
	Routing string `json:"routing"`
	Depends string `json:"depends,omitempty"`
	// Media: no chat goes to the group, whose members make images or
	// videos or serve speech, transcriptions, embeddings or rerank. Its
	// rows are weighed as such a request is (candidate.media).
	Media bool `json:"media,omitempty"`
	// Rows are the keys and accounts in the order a request would try
	// them, the first first; Out those it leaves out now (at a cap, without the model).
	Rows []PlanRow `json:"rows"`
	Out  []PlanRow `json:"out,omitempty"`
}

// PlanRow is one key or account of a GroupPlan, with what the gateway
// weighed it by (Weighed) and the group's member it is of, as the group
// spells it.
type PlanRow struct {
	Weighed
	Member string `json:"member"`
}

// planFrom is the API a preview plans a request for: keys made for one
// API are weighed for it as System One's are.
const planFrom = provider.Chat

// PlanGroup is g's GroupPlan, for a draft not saved yet as well: its
// members found now (provider.MembersOf).
func PlanGroup(g provider.Group) GroupPlan {

	out := GroupPlan{Routing: g.Routing, Rows: []PlanRow{}}
	ms := provider.MembersOf(g)
	pl := planned{dry: true, decides: g.Decides()}
	if len(ms) == 0 {
		// no chat goes to it: where a request for what its members make
		// or serve would go
		ms = provider.NoChatMembersOf(g)
		out.Media = len(ms) > 0
		pl.media = out.Media
	}
	// the member a row is of
	memberOf := func(w Weighed) string {
		for _, m := range ms {
			if m.Provider.ID == w.Provider && m.Model == w.Model {
				return m.ID
			}
		}
		return ""
	}
	if len(ms) > 0 {
		cs, pl := planGroupFor(g, ms, planFrom, pl)
		for i, c := range cs {
			if i >= len(pl.order) {
				break
			}
			out.Rows = append(out.Rows, PlanRow{Weighed: pl.order[i], Member: cmp.Or(c.member, memberOf(pl.order[i]))})
		}
		for _, w := range pl.left {
			if w.Held {
				continue // held to the accounts the group names: the user's own choice
			}
			out.Out = append(out.Out, PlanRow{Weighed: w, Member: memberOf(w)})
		}
	}
	return out
}

// builtinStrategy is routing's strategy when it is one of magpie's own
// (Smart, or routes.Builtin), whose state a preview reads by routes.Peek
// and leaves as it was. A plugin's own may keep state of its own, so a
// preview doesn't run it (ok false): its pool is left in its order.
func builtinStrategy(routing string) (routes.Strategy, bool) {
	if routing == "" {
		return routes.Smart, true
	}
	st, ok := routes.Builtin[routing]
	return st, ok
}
