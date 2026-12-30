package provider

import (
	"errors"

	"github.com/yetone/magpie/internal/ident"
	"github.com/yetone/magpie/internal/settings"
)

var modelIDHooks []func(from, to string) error

// OnModelID registers a store that keeps exact model references outside
// the providers and settings files, notified after SetModelID saves
func OnModelID(f func(from, to string) error) { modelIDHooks = append(modelIDHooks, f) }

func modelIDMoved(from, to string) error {
	var errs []error
	if ModelMoved != nil {
		errs = append(errs, ModelMoved(from, to))
	}
	for _, f := range modelIDHooks {
		errs = append(errs, f(from, to))
	}
	return errors.Join(errs...)
}

// MovedModelRef gives an exact model reference the id it is listed by now,
// preserving an agent's magpie/ prefix and leaving patterns as written
func MovedModelRef(ref, from, to string) string {
	pre, rest := "", ref
	if p, r, ok := ident.Cut(ref); ok {
		pre, rest = p, r
	}
	if rest == from {
		return pre + to
	}
	return ref
}

// moveModelJobRefs carries model picks and exact filters to a model's new
// id, keeping any context the user already set under that id
func moveModelJobRefs(s *settings.Settings, from, to string) {
	move := func(ref string) string { return MovedModelRef(ref, from, to) }
	mapJobModels(s, move)
	for _, contexts := range s.AgentContexts {
		moveKeys(contexts, move)
	}
}
