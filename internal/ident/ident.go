// Package ident is the id agents know MegaPie by, as a provider in their
// configs and before the models it serves: megapie/<provider>/<model>. One
// written under the old id (legacy.Agents) is taken alike.
package ident

import (
	"strings"

	"github.com/yetone/magpie/internal/legacy"
)

const ID = "megapie"

// IDs are the ids an agent may know it by, its own first.
func IDs() []string { return []string{ID, legacy.Agents} }

// Is says whether id is one of them.
func Is(id string) bool { return id == ID || id == legacy.Agents }

// Cut is a model without the megapie/ before it, that prefix, and whether
// it had one.
func Cut(ref string) (pre, rest string, ok bool) {
	for _, id := range IDs() {
		if r, ok := strings.CutPrefix(ref, id+"/"); ok {
			return id + "/", r, true
		}
	}
	return "", ref, false
}

// Trim is Cut's rest alone.
func Trim(ref string) string {
	_, rest, _ := Cut(ref)
	return rest
}
