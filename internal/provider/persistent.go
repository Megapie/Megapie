package provider

import (
	"fmt"
	"slices"
	"strings"
)

// Codex sends this listed mode as "disabled" on Responses (openai_models/reasoning_effort.rs).
const PersistentEffort = "persistent"

// SetsPersistent reports whether p is a provider whose models the user may
// give Persistent themselves (MiPoNianYou on X: a custom provider's Astra
// had none, and magpie lowered it to max): a key's, not an account, whose
// list says it, nor a plugin's or another magpie's, whose lists are theirs.
func (p *Provider) SetsPersistent() bool {
	return p.Account == nil && !p.IsPlugin() && !p.IsRemoteMagpie()
}

// CanSayPersistent reports whether Persistent can be said of model at p: a
// key's provider asking it on the Responses API, the one with a word for
// it. Responses is among the APIs model is asked on (APIs: the one the
// user set, else its list's), or among those p speaks where no list says.
func (p *Provider) CanSayPersistent(model string) bool {
	if !p.SetsPersistent() {
		return false
	}
	speaks := p.Speaks()
	apis := p.apisAmong(speaks, model)
	if len(apis) == 0 {
		apis = speaks
	}
	return slices.Contains(apis, Responses)
}

// HasPersistent reports whether the provider or user listed this level.
func (p *Provider) HasPersistent(model string) bool {
	return slices.Contains(p.Efforts(model), PersistentEffort)
}

// HandLevels are the levels the user may give p's model by hand: Levels,
// and Persistent last where it can be said (CanSayPersistent), whatever
// the model is called: a relay names its Astra as it likes. Shared: not
// to be changed.
func (p *Provider) HandLevels(model string) []string {
	if p.CanSayPersistent(model) {
		return anyLevels
	}
	return Levels
}

// anyLevels are the levels settings may hold of a model by the user's word.
var anyLevels = append(slices.Clone(Levels), PersistentEffort)

// Sayable is levels, set by hand, without Persistent where p is a key's
// provider that doesn't ask model on Responses (any more): its API was
// changed after. An account's are as its list says.
func (p *Provider) Sayable(model string, levels []string) []string {
	if !slices.Contains(levels, PersistentEffort) || !p.SetsPersistent() || p.CanSayPersistent(model) {
		return levels
	}
	return slices.DeleteFunc(slices.Clone(levels), func(l string) bool { return l == PersistentEffort })
}

// notHandLevel says why l can't be given to p's model by hand.
func (p *Provider) notHandLevel(model, l string) error {
	if strings.EqualFold(strings.TrimSpace(l), PersistentEffort) {
		if !p.SetsPersistent() {
			return fmt.Errorf("persistent is set on a provider you added by its key; %s's list says which of its models have it", p.ID)
		}
		return fmt.Errorf("persistent can be said on the Responses API only, and %s/%s isn't asked on it", p.ID, model)
	}
	return fmt.Errorf("%q is not a reasoning level (they are %s)", l, strings.Join(p.HandLevels(model), ", "))
}
