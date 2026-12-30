// Package applink says which links open MegaPie: megapie://, its own, and
// magpie://, which vendors, plugin authors and usemagpie.ai hand out.
package applink

import "strings"

// Scheme is MegaPie's own.
const Scheme = "megapie"

// Schemes are all it registers with the system and reads alike.
func Schemes() []string { return []string{Scheme, "magpie"} }

// IsScheme is whether s, a parsed link's scheme, is one of them.
func IsScheme(s string) bool {
	for _, x := range Schemes() {
		if strings.EqualFold(s, x) {
			return true
		}
	}
	return false
}

// Is is whether s is a link under one of them, well formed or not.
func Is(s string) bool {
	scheme, _, ok := strings.Cut(s, ":")
	return ok && IsScheme(scheme)
}
