package access

import (
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// ListsModel matches both a provider's model ID and the name the user gave it.
func (who Identity) ListsModel(p *provider.Provider, model string) bool {
	if who.Allows(p.ID + "/" + model) {
		return true
	}
	if own := p.OwnModelID(model); own != model {
		return who.Allows(p.ID + "/" + own)
	}
	if local := p.ListedModelID(model); local != model {
		return who.Allows(p.ID + "/" + local)
	}
	return false
}

func (who Identity) SpentFor(p *provider.Provider, model string) (SpentScope, bool) {
	if len(who.Spent) == 0 {
		return SpentScope{}, false
	}
	return who.SpentOn(p.CountedAs(model))
}

// SpentOnMembers reports the last limit to reset among the group's models.
func (who Identity) SpentOnMembers(members []provider.Member) (SpentScope, bool) {
	var last SpentScope
	found := false
	for i := range members {
		m := &members[i]
		if s, ok := who.SpentFor(&m.Provider, m.Model); ok && (!found || s.Reset.After(last.Reset)) {
			last, found = s, true
		}
	}
	return last, found
}

// AllowsModel adds current spending limits to the list used for display.
func (who Identity) AllowsModel(p *provider.Provider, model string) bool {
	_, spent := who.SpentFor(p, model)
	return !spent && who.ListsModel(p, model)
}

func (who Identity) AllowsAllModelsOf(pid string) bool {
	return len(who.Spent) == 0 && (len(who.Models) == 0 || slices.ContainsFunc(who.Models, func(m string) bool {
		return m == "*" || strings.EqualFold(m, pid+"/*")
	}))
}

// An auto group has both a public model name and a canonical routing ID.
func (who Identity) namesAutoGroup(id string) bool {
	if !strings.HasPrefix(id, provider.GroupPrefix+"auto-") {
		return false
	}
	for _, p := range who.Models {
		if !strings.Contains(p, "*") && strings.HasPrefix(p, provider.AutoPrefix) && strings.EqualFold(provider.CanonicalRef(p), id) {
			return true
		}
	}
	return false
}

func (who Identity) NamesGroup(g *provider.Group) bool {
	if g.ID == "" {
		return false
	}
	id := provider.GroupPrefix + g.ID
	return who.Allows(id) || who.Allows(g.Ref()) || who.namesAutoGroup(id)
}

// Group bindings also cover keys issued by a bound key. Local calls without a key are exempt.
func (who Identity) BarredFromGroup(g *provider.Group) bool {
	if len(g.Keys) == 0 || who.KeyID == "" {
		return false
	}
	for k := &who; k != nil; k = k.Issuer {
		if k.KeyID != "" && slices.Contains(g.Keys, k.KeyID) {
			return false
		}
	}
	return true
}

func (who Identity) listsMember(m *provider.Member) bool {
	return who.ListsModel(&m.Provider, m.Model) || who.Allows(m.ID)
}

// A named group grants its members only through that group. A discovered
// group can also be used when every member is allowed. Spent members are
// excluded when choosing a destination, so the remaining ones stay usable.
func (who Identity) AllowsGroup(g *provider.Group, members []provider.Member) bool {
	if who.BarredFromGroup(g) {
		return false
	}
	if who.NamesGroup(g) {
		return true
	}
	if !g.Auto && !strings.HasPrefix(g.ID, "auto-") && !who.AccountModels {
		return false
	}
	if len(members) == 0 {
		return !who.Restricted()
	}
	for i := range members {
		if !who.listsMember(&members[i]) {
			return false
		}
	}
	return true
}

// AllowedMembers returns a read-only selection. A caller cannot grant access
// to a member just by presenting a group ID from the key's model list.
func (who Identity) AllowedMembers(g *provider.Group, members []provider.Member) []provider.Member {
	if !who.AllowsGroup(g, members) {
		return nil
	}
	if len(who.Spent) == 0 {
		return members
	}
	out := make([]provider.Member, 0, len(members))
	for i := range members {
		m := &members[i]
		if _, spent := who.SpentFor(&m.Provider, m.Model); !spent {
			out = append(out, *m)
		}
	}
	return out
}
