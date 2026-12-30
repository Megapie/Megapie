// Package agy recognizes notices returned by Antigravity plugins and relays.
package agy

import (
	"time"

	"github.com/yetone/magpie/internal/lazyre"
)

const (
	CLIID = "agy-cli"
	TUIID = "agy-tui"
)

// IsProvider takes the plugin's own ID, which survives a local rename.
func IsProvider(id string) bool {
	return id == CLIID || id == TUIID
}

// A bare RESOURCE_EXHAUSTED from agy-tui can describe the model pool
// without giving a reset (plugins#2702). A relay needs the bridge prefix
// or Code Assist's explicit model wording (#10633).
var (
	poolLimit       = lazyre.New(`(?i)\b(?:individual|third-party) quota reached\b|\bexhausted your capacity on this model\b|\bantigravity quota (?:or rate limit )?reached\b|\bantigravity rate limited\b|\b\d+-(?:hour|day|week|month) (?:[a-z-]+ ){0,3}usage limit reached\b`)
	relayedLimit    = lazyre.New(`(?i)\bagy(?: bridge|-tui): antigravity (?:quota (?:or rate limit )?reached|rate limited)\b|\bexhausted your capacity on this model\b`)
	toolLoadFailure = lazyre.New(`(?i)\bagy bridge: agy (?:never loaded|can't load) the request's \d+ tools?\b`)
	reset           = lazyre.New(`(?i)\b(?:quota will reset after|(?:individual|third-party) quota reached\b[^\n]{0,160}?\bresets in) ((?:\d+h)?(?:\d+m)?(?:\d+(?:\.\d+)?s)?)`)
)

// ModelLimit requires a recognizable upstream message on a relay.
func ModelLimit(words []byte, googleSignIn bool) bool {
	if googleSignIn {
		return poolLimit.Match(words)
	}
	return relayedLimit.Match(words)
}

// ToolsUnloaded identifies failure of agy-cli's own MCP bridge before
// the account receives the request (GoldenLoaf12h on X).
func ToolsUnloaded(words []byte) bool {
	return toolLoadFailure.Match(words)
}

// ResetAfter reads the composite duration in an agy or Code Assist notice.
func ResetAfter(words []byte) time.Duration {
	m := reset.FindSubmatch(words)
	if m == nil || len(m[1]) == 0 {
		return 0
	}
	d, err := time.ParseDuration(string(m[1]))
	if err != nil {
		return 0
	}
	return d
}
