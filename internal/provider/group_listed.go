package provider

// A routing group's "Listed as" (Group.ListedAs, 煮酒 on Discord): the
// id agents are given for it, as a model's own "Listed as" is
// (localid.go). A group's id is lowercase (GroupSlug), so a user who
// wants their agents to show GLM-5.3-Flash lists the group glm-5.3-flash
// so: the catalog names it group/GLM-5.3-Flash (Group.Ref), and every
// list and config built from the catalog with it.
//
// Inside magpie the group keeps its id: members, a
// key's limits and the usage log name it group/<id>, and a request for
// group/<listed>, in any case, is taken back to that before anything
// reads it (CanonicalRef), as a found group's auto/<model> is. group/<id>
// stays the group's too. A listed name never shadows another group: it
// is no other group's id, former id or listed name (cleanListedAs), a
// group's own id wins over a listed name written into the file by hand,
// and a bare id is a provider's model before it is a listed name
// (listedIn).

import (
	"slices"
	"strings"
	"sync"
)

// listedIndex is the listed names of the groups providers.json has.
type listedIndex struct {
	// byName: a listed name, lowercase, to its group's id
	byName map[string]string
	// ofID: a group's id to its listed name
	ofID map[string]string
	// ids: every group's id and former id, which a listed name never
	// takes from it
	ids map[string]bool
}

var listedMemo struct {
	sync.Mutex
	at *Group
	n  int
	v  listedIndex
}

// listedGroups is the listed names of the groups saved, built again only
// when providers.json is (storedFile's parse is kept until it changes):
// CanonicalRef asks it for every group/<id> it is given.
func listedGroups() listedIndex {
	gs := storedFile().Groups
	var at *Group
	if len(gs) > 0 {
		at = &gs[0]
	}
	listedMemo.Lock()
	defer listedMemo.Unlock()
	if at != nil && listedMemo.at == at && listedMemo.n == len(gs) {
		return listedMemo.v
	}
	var v listedIndex
	for _, g := range gs {
		if g.ListedAs == "" || g.Hidden {
			continue
		}
		if v.byName == nil {
			v.byName, v.ofID, v.ids = map[string]string{}, map[string]string{}, map[string]bool{}
		}
		v.byName[strings.ToLower(g.ListedAs)] = g.ID
		v.ofID[g.ID] = g.ListedAs
	}
	if v.byName != nil {
		for _, g := range gs {
			v.ids[g.ID] = true
			for _, id := range g.Former {
				v.ids[id] = true
			}
		}
	}
	listedMemo.at, listedMemo.n, listedMemo.v = at, len(gs), v
	return v
}

// splitGroupRef is ref, group/<name>[:effort][1m], in its parts: the
// name, ":<effort>" when one of MemberEfforts follows it, and whether
// Claude Code's [1m] mark does.
func splitGroupRef(ref string) (name, level string, marked, ok bool) {
	s := strings.TrimSpace(ref)
	s, marked = strings.CutSuffix(s, "[1m]")
	name, ok = strings.CutPrefix(s, GroupPrefix)
	if !ok || name == "" {
		return "", "", false, false
	}
	if i := strings.LastIndex(name, ":"); i > 0 && slices.Contains(MemberEfforts, strings.ToLower(name[i+1:])) {
		name, level = name[:i], ":"+strings.ToLower(name[i+1:])
	}
	return name, level, marked, true
}

func joinGroupRef(name, level string, marked bool) string {
	out := GroupPrefix + name + level
	if marked {
		out += "[1m]"
	}
	return out
}

// listedCanonical is CanonicalRef of a group/<name>: the group listed as
// name, in any case, by its own id, the effort and [1m] after it kept;
// ref as it is when name is a group's own or former id, or no group's
// listed name.
func listedCanonical(ref string) string {
	idx := listedGroups()
	if len(idx.byName) == 0 {
		return ref
	}
	name, level, marked, ok := splitGroupRef(ref)
	if !ok || idx.ids[name] {
		return ref
	}
	gid, ok := idx.byName[strings.ToLower(name)]
	if !ok {
		return ref
	}
	return joinGroupRef(gid, level, marked)
}

// listedPublic is PublicRef of a group/<id>: group/<listed> for a group
// listed so, the effort and [1m] after it kept; ref as it is for any
// other.
func listedPublic(ref string) string {
	idx := listedGroups()
	if len(idx.ofID) == 0 {
		return ref
	}
	name, level, marked, ok := splitGroupRef(listedCanonical(ref))
	if !ok {
		return ref
	}
	l, ok := idx.ofID[name]
	if !ok {
		return ref
	}
	return joinGroupRef(l, level, marked)
}

// ListedAsOf is the name the group id is listed as (Group.ListedAs), ""
// for none or no such group.
func ListedAsOf(id string) string {
	return listedGroups().ofID[strings.ToLower(strings.TrimSpace(id))]
}

// listedIn is the group of all listed as the bare id, by its own id
// (GroupFor): never one a provider serves a model by that id, which is
// that provider's.
func listedIn(all []Group, id string, off bool) (string, bool) {
	i := slices.IndexFunc(all, func(g Group) bool {
		return !g.Hidden && g.Disabled == off && g.ListedAs != "" && strings.EqualFold(g.ListedAs, id)
	})
	if i < 0 {
		return "", false
	}
	for _, e := range providerEntries() {
		if e.Model == id || e.ID == id {
			return "", false
		}
	}
	return GroupPrefix + all[i].ID, true
}
