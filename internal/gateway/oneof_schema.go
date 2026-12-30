package gateway

import (
	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// toolOneOfAsAnyOf is body with every oneOf in its tools' schemas named
// anyOf, for the routers whose models are served behind a grammar
// compiler (xgrammar) that refuses oneOf: OpenRouter's ModelRun answered
// a tool of Codex's (mcp__codex_app__automation_update) "unsupported
// schema keyword: oneOf with overlapping or non-provably-disjoint
// branches", 400, through Cline (H20 on Discord), and takes anyOf. To a
// model choosing what to call, one of the branches is what either says.
// The key is renamed in place, the same length, so nothing else of the
// body changes and a cache keeps its prefix.
func toolOneOfAsAnyOf(p provider.Provider, to provider.Protocol, body []byte) []byte {
	if !(p.IsCline() || p.IsKilo() || provider.HostOf(p.Base(to)) == "openrouter.ai") {
		return body
	}
	if !bodyHas(body, `"oneOf"`) {
		return body
	}
	var edits []rawEdit
	w := schemaWalk{keyword: func(_, key, _ gjson.Result) bool {
		if key.Str == "oneOf" {
			edits = append(edits, rawEdit{key.Index, key.Index + len(key.Raw), key.Raw, `"anyOf"`})
		}
		return true
	}}
	eachToolSchema(body, w.walk)
	return spliceValues(body, edits)
}
