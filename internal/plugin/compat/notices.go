// Package compat reads the notices added by the community plugins.
package compat

import (
	"bytes"
	"strings"
)

// Grok Build calls the plan allowance a balance (@justacati on X).
func PlanSpent(id string, words []byte) bool {
	return strings.TrimSuffix(id, "-plugin") == "plugin:grok" && bytes.Contains(bytes.ToLower(words), []byte("usage balance exhausted"))
}

// AutoClaw explains why a failed credit request leaves the sign-in valid
// (magpie-community/plugins packages/autoclaw, keptRefusal). Only the vendor's words describe the failure.
var autoClawNote = []byte("while the credits route takes the same sign-in, so the account is not signed out")

func VendorWords(words []byte) []byte {
	if bytes.Contains(words, autoClawNote) {
		return bytes.ReplaceAll(words, autoClawNote, nil)
	}
	return words
}
