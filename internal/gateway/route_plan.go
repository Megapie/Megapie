package gateway

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/yetone/magpie/internal/provider"
)

func (m *modelRoute) generationModel(r *http.Request, p *provider.Provider, clients *Agents) (string, *modelRefusal) {
	model, ok, denied := m.resolve(r, p, true)
	if denied != nil {
		return "", denied
	}
	if ok {
		if p.OnlyDecides(model) {
			return "", &modelRefusal{400, "a decision model", decisionModelRefused(m.named)}
		}
		return model, nil
	}
	if nameTold(r, m.id) {
		if msg, off := switchedOffOf(m.id, m.named); off {
			return "", &modelRefusal{404, "provider switched off", msg}
		}
		if name, off := disabledGroupOf(m.id); off {
			msg := fmt.Sprintf("the routing group %s is switched off in MegaPie, so %q is not served; switch it on again on MegaPie's Routing page to use it", name, m.named)
			return "", &modelRefusal{404, "group switched off", msg}
		}
		if msg, ok := decidesOnly(m.id); ok {
			return "", &modelRefusal{400, "a decision group", msg}
		}
		if msg, ok := noChatGroupRefused(m.id); ok {
			return "", &modelRefusal{400, "a group with no chat model", msg}
		}
		if g, ok := emptyGroup(m.id); ok {
			return "", &modelRefusal{404, "unknown model", emptyGroupError(g)}
		}
	}
	return "", &modelRefusal{404, "unknown model", m.unknown(r, clients)}
}

func (m *modelRoute) plan(r *http.Request, from provider.Protocol, body []byte, p *provider.Provider, model string, g *provider.Group, members []provider.Member) ([]candidate, planned) {
	if g != nil || p.CapCareful || len(p.Fallback) > 0 {
		if ps, models := carefulOf(*p, model, members); anyCareful(ps) {
			readCareful(r.Context(), ps, models)
		}
	}
	request := planned{size: len(body)}
	if g != nil {
		if g.Routing == provider.Rotate || slices.ContainsFunc(members, func(m provider.Member) bool { return m.Provider.Routing == provider.Rotate }) {
			request.withinTurn = factsOf(from, body).within
		}
		return planGroupFor(*g, members, from, request)
	}
	// Codex has already tried its own sign-in. Plan the remaining groups
	// once so their account rotation advances just once for this request.
	handed := handedOnOf(r) != nil
	if handed {
		if q := groupsAfter(*p, model); q != nil {
			p = q
		}
	}
	cs, pl := planFor(p, model, from, request)
	if handed {
		cs, pl = fallbacksOnly(cs, pl, p.ID, model)
	} else if len(cs) == 0 && len(pl.capped) != 0 && !p.CapStop && !namedProvider(r, m.named) {
		if q := groupsAfter(*p, model); q != nil {
			cs, pl = planFor(q, model, from, request)
		}
	}
	id := p.ID + "/" + model
	if provider.IsFastPick(m.agent, id) {
		fastPick(cs, pl, p.ID, model, provider.IsUltraPick(m.agent, id))
	} else if tier := provider.ModelTier(p.ID, model); tier != "" {
		fastPick(cs, pl, p.ID, model, tier == "ultrafast")
	}
	return cs, pl
}

func (m *modelRoute) allowedHere(r *http.Request, cs []candidate, pl planned) ([]candidate, planned, []candidate, *modelRefusal) {
	cs, pl = candsWithout(cs, pl, func(c *candidate) bool { return heldOnly(r, c.p, c.model) })
	if selves := callerOf(r).selves; len(selves) > 0 {
		had := len(cs) > 0
		var dropped bool
		cs, pl, dropped = notBack(cs, pl, selves)
		if had && dropped && len(cs) == 0 && len(pl.held) == 0 && len(pl.capped) == 0 {
			return nil, pl, nil, &modelRefusal{http.StatusLoopDetected, "every way goes back to a MegaPie it came through", cameBackError}
		}
	}
	cs, pl, local := notElsewhere(r.Context(), cs, pl)
	if len(local) > 0 && len(cs) == 0 && len(pl.held) == 0 && len(pl.capped) == 0 {
		msg := provider.LocalFolderError(local[0].p, m.named)
		return nil, pl, local, &modelRefusal{http.StatusForbidden, msg, msg}
	}
	return cs, pl, local, nil
}

// Keep the order and the trace paired. Only try unknown support when
// none of the remaining members is known to accept this input.
func inputCandidates(cs []candidate, order []Weighed, supports func(*candidate) (known, accepts bool)) ([]candidate, []Weighed) {
	var picked []int
	certain := false
	for i := range cs {
		known, accepts := supports(&cs[i])
		if known && !accepts || !known && certain {
			continue
		}
		if known && !certain {
			picked = picked[:0]
			certain = true
		}
		picked = append(picked, i)
	}
	if len(picked) == len(cs) {
		return cs, order
	}
	kept, weighed := make([]candidate, len(picked)), make([]Weighed, len(picked))
	for i, k := range picked {
		kept[i], weighed[i] = cs[k], order[k]
	}
	return kept, weighed
}

func (s *Server) acceptsImage(c *candidate) (known, accepts bool) {
	in := c.imageInput()
	if !s.blindTo(c.p.ID, c.model, in) {
		return true, true
	}
	return in != nil || s.sightRefused(c.p.ID, c.model), false
}

func acceptsVideo(c *candidate) (known, accepts bool) {
	in := videoInput(c.p.ID, c.model)
	return in != nil, in != nil && *in
}
