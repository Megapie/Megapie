package provider

import (
	"slices"
	"strings"
)

// OffersMedia applies to an automatic choice between providers. A named
// provider or a selected group can still use an unlisted model (#11839).
func (p *Provider) OffersMedia(kind, model string) bool {
	if p.Unlisted || slices.Contains(heldSettings().HiddenModels[EveryAgent], p.ID+"/"+model) {
		return false
	}
	switch kind {
	case KindImage:
		return !p.DrawerHidden(model)
	case KindVideo:
		return !p.VideomakerHidden(model)
	}
	return !p.APIModelHidden(model)
}

// KindGroup resolves the exact model on one API when a request arrives
// (#5339). Routing suggests separate same-model groups for these models.
// Only the suggested groups have editable membership and order.

// kindPrefix starts a group of one kind's id: "auto-embedding:<model>".
// Suggested groups use "auto-" and a slug without a colon.
const kindPrefix = "auto-"

// KindGroupID is the id of the group of the API kind's model: its exact
// id, as the providers list it.
func KindGroupID(kind, model string) string {
	return kindPrefix + kind + ":" + model
}

// kindModelOf is the model a group of kind's ref names: "group/" and
// KindGroupID's id, or the model's own id. ok is false for a group ref of
// another kind or of no kind.
func kindModelOf(kind, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	gid, isGroup := GroupIDOf(ref)
	if !isGroup {
		return ref, ref != ""
	}
	model, ok := strings.CutPrefix(gid, kindPrefix+kind+":")
	return model, ok && model != ""
}

// KindGroup is the group of the API kind's model ref names, with its
// members ready now: each provider has serves say serves the model under
// exactly that id, in the order the providers were added, none switched
// off. ref is the group's
// id ("group/auto-embedding:embed-1") or the model's own ("embed-1", which
// the route asks for: GroupFor by route). ok is false when no provider
// serves it; a group of one member is the model of that one.
func KindGroup(kind, ref string, serves func(p Provider, model string) bool) (Group, []Member, bool) {
	model, ok := kindModelOf(kind, ref)
	if !ok {
		return Group{}, nil, false
	}
	g := Group{ID: KindGroupID(kind, model), Name: model, Auto: true}
	named := IsGroupRef(ref)
	var ms []Member
	for _, p := range All() {
		if !p.On() || p.DecideOnly() || p.ServesNone() || !serves(p, model) {
			continue
		}
		if !named && !p.OffersMedia(kind, model) {
			continue
		}
		id := p.ID + "/" + model
		g.Members = append(g.Members, id)
		ms = append(ms, Member{ID: id, Provider: p, Model: model})
	}
	return g, ms, len(ms) > 0
}
