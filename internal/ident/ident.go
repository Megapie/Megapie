// Package ident is the id agents know MegaPie by, as a provider in their
// configs and before the models it serves: megapie/<provider>/<model>. One
// written under the old id (legacy.Agents) is taken alike.
package ident

import (
	"strings"

	"github.com/yetone/magpie/internal/lazyre"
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

// dshRoute is what MegaPie calls its routes in DeepSeek Harness: its id for
// Chat Completions, with a protocol after it for another, and -gateway
// before that where a route of the user's has the name already. Magpie, with
// the provider's name before its models' (until 2026-12-27), gave every
// provider a route of its own: magpie-by-<provider>, its protocol after two
// dashes.
var dshRoute = lazyre.New(`^(` + strings.Join(IDs(), "|") + `)(?:-gateway)?(?:(-(?:responses|anthropic|gemini))|-by-[a-z0-9]+(?:-[a-z0-9]+)*(?:-(-(?:responses|anthropic|gemini)))?)?$`)

// DshRoute reads name as one of MegaPie's routes in DeepSeek Harness: the id
// it begins with, and what a route of its protocol has after the id
// ("-responses", "" for Chat Completions).
func DshRoute(name string) (id, proto string, ok bool) {
	m := dshRoute.FindStringSubmatch(name)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2] + m[3], true
}
