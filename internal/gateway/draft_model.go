package gateway

import (
	"slices"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// GroupDraftModel picks from the enabled models that accept images.
func GroupDraftModel() string {
	m, _ := groupDraftModel()
	return m
}

func groupDraftModel() (string, bool) {
	r := draftModels()
	if len(r) == 0 {
		return "", false
	}
	return r[0].model, r[0].ready
}

type draftCandidate struct {
	model string
	ready bool
}

func draftModels() []draftCandidate {
	tier := func(p provider.Provider, c smallCand) int {
		plan := p.Account != nil && (p.Account.Agent == "claude" || p.Account.Agent == "codex")
		switch {
		case p.KeptToSome():
			return 4 // not every agent's images may be asked of it
		case plan && c.large:
			return 3
		case p.Account != nil && p.Account.Agent == "claude":
			return 0
		case p.Account != nil && p.Account.Agent == "codex":
			return 1
		case p.Account == nil:
			return 2
		}
		return 3
	}
	type ranked struct {
		draftCandidate
		tier int
		cost float64
	}
	var rs []ranked
	for _, p := range provider.All() {
		if !p.On() || p.DecideOnly() {
			continue
		}
		cs := keptSmallCands(p, "sees", seesAt(p.ID))
		c, ready := smallReadyOf(p, cs, provider.Chat)
		if c.id == "" {
			continue
		}
		rs = append(rs, ranked{draftCandidate{p.ID + "/" + c.id, ready}, tier(p, c), c.cost})
	}
	slices.SortStableFunc(rs, func(a, b ranked) int {
		switch {
		case a.ready != b.ready:
			if a.ready {
				return -1
			}
			return 1
		case a.tier != b.tier:
			return a.tier - b.tier
		case a.cost < b.cost:
			return -1
		case a.cost > b.cost:
			return 1
		}
		return 0
	})
	out := make([]draftCandidate, len(rs))
	for i, r := range rs {
		out[i] = r.draftCandidate
	}
	return out
}

// sees is whether a model takes images.
func sees(m catalog.Model) bool {
	return m.Images && (m.ImageInput == nil || *m.ImageInput)
}

// seesAt is sees for provider pid's models, the user's answer first
// (provider.SetModelImage, magpie model spec --vision): a model they
// marked text-only is never picked to describe images, and one they
// marked as seeing is. smallKept is stamped by settings.json too, so a
// change is read on the next pick.
func seesAt(pid string) func(catalog.Model) bool {
	return func(m catalog.Model) bool {
		if v, ok := provider.ImageOverride(pid, m.ID); ok {
			return v
		}
		return sees(m)
	}
}
