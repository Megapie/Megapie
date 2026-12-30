package provider

import (
	"slices"
	"strings"
)

// A decision group is a routing group of decision models (Jev and the
// like) and nothing else (ARNO on Discord: 给decision模型也加上group功能):
// a System One request naming it (/v1/systemone, "group/<id>" or the
// group's id or name) goes to its models as a conversation goes to a
// chat group's, the next asked when one fails. It holds no conversation,
// so it is kept out of the agents' catalog, a chat group can't hold it,
// and it takes nothing that shapes a conversation: no patterns, levels or
// fast mode.

// decidingMember reports whether a group's member names a decision model:
// "provider/model" whose provider answers model at its decision API, on
// or not. A group, or a member with an effort of its own, is not one.
func decidingMember(id string) bool {
	if IsGroupRef(id) {
		return false
	}
	if IsDecider(id) {
		return true
	}
	pid, model, ok := strings.Cut(id, "/")
	if !ok || model == "" {
		return false
	}
	// only read: the provider as All gives it, not Find's copy of it, made
	// for each member of each group on every load of the Routing page
	p := lookIn(sharedAll(), pid)
	return p != nil && p.DecidesModel(model)
}

// Decides reports whether g is a decision group: every model it names is
// a decision model.
func (g Group) Decides() bool {
	return len(g.Members) > 0 && !slices.ContainsFunc(g.Members, func(m string) bool { return !decidingMember(m) })
}

// DecisionGroup reports whether ms, a group's models as they resolve now,
// are decision models, every one: the group answers System One, not a
// conversation.
func DecisionGroup(ms []Member) bool {
	return len(ms) > 0 && !slices.ContainsFunc(ms, func(m Member) bool { return !m.Provider.DecidesModel(m.Model) })
}

// ServedDecisionGroup is a decision group the gateway answers System One
// for now, and its models as a request to it resolves them.
type ServedDecisionGroup struct {
	Group   Group
	Members []Member
}

// ServedDecisionGroups are the decision groups a System One request may
// name now (the gateway's decisionGroupOf): not hidden or switched off,
// with a model left to ask. Catalog keeps them out, as no agent converses
// with one, so a list of what the gateway serves (the Gateway page's)
// takes them from here (KaCli on Discord: a group of Jev models was
// nowhere on it).
func ServedDecisionGroups() []ServedDecisionGroup {
	var out []ServedDecisionGroup
	for _, g := range sharedGroups() { // only read: FindGroup copies the one it finds
		if g.Hidden || g.Disabled || !g.Decides() {
			continue
		}
		if found, ms, ok := FindGroup(GroupPrefix + g.ID); ok && len(ms) > 0 {
			out = append(out, ServedDecisionGroup{found, ms})
		}
	}
	return out
}
