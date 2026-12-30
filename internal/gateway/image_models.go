package gateway

import (
	"cmp"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// ImageModel is a model magpie draws with, as an agent's own list of
// image models names it (Pi's, internal/agent/pi_extension.go).
type ImageModel struct {
	ID     string // provider/model, what /v1/images takes as model
	Name   string // as the agent's list names its chat models (provider.LabelsFor)
	Images bool   // it takes images as input too
}

// ImageModelsFor lists enabled provider models for an agent's own picker.
func ImageModelsFor(agent string) []ImageModel {
	var all []string
	names := provider.HeldSettings().ModelNames
	known := map[string]int{}
	var es []provider.Entry
	var takes []bool
	for _, p := range provider.All() {
		if !p.On() || p.DecideOnly() {
			continue
		}
		for _, m := range OfferedDrawers(p) {
			if ref := p.ID + "/" + m.ID; !slices.Contains(all, ref) {
				all = append(all, ref)
			}
		}
		for _, m := range Drawers(p) {
			ref := p.ID + "/" + m.ID
			if _, ok := known[ref]; ok {
				continue
			}
			e := provider.Entry{ID: ref, Model: m.ID, Name: cmp.Or(m.Name, m.ID), Plain: m.Plain, By: m.By, Provider: &p}
			if n, ok := names[ref]; ok && n != "" {
				e.Name, e.Default = n, e.Name
			}
			known[ref] = len(es)
			es, takes = append(es, e), append(takes, m.Images)
		}
	}
	if len(all) == 0 {
		return nil
	}
	labels := provider.LabelsFor(agent, es)
	barred := barredFor(agent)
	out := make([]ImageModel, 0, len(all))
	for _, ref := range all {
		if pid, _, _ := strings.Cut(ref, "/"); slices.Contains(barred, pid) {
			continue // the agent may not draw on it (OnlyAgents)
		}
		m := ImageModel{ID: ref, Name: ref}
		if i, ok := known[ref]; ok {
			m.Name, m.Images = labels[i], takes[i]
		}
		out = append(out, m)
	}
	return out

}
