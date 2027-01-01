package gateway

import (
	"encoding/json"

	"strings"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
)

func isThinkingBlock(b gjson.Result) bool {
	t := b.Get("type").String()
	return t == "thinking" || t == "redacted_thinking"
}

// withoutThinkingBlocks leaves out of a Messages body each thinking or
// redacted_thinking block drop says to, at message m, block i, and an
// assistant message that had only those.
func withoutThinkingBlocks(body []byte, drop func(m, i int, b gjson.Result) bool) []byte {
	var q map[string]json.RawMessage
	var msgs []json.RawMessage
	if decodeJSON(body, &q) != nil || decodeJSON(q["messages"], &msgs) != nil {
		return body
	}
	out := make([]json.RawMessage, 0, len(msgs))
	changed := false
	for mi, raw := range msgs {
		content := topGet(raw, "content")
		if !content.IsArray() {
			out = append(out, raw)
			continue
		}
		var kept []json.RawMessage
		gone := false
		for bi, b := range content.Array() {
			if isThinkingBlock(b) && drop(mi, bi, b) {
				gone = true
				continue
			}
			kept = append(kept, json.RawMessage(b.Raw))
		}
		if !gone {
			out = append(out, raw)
			continue
		}
		changed = true
		if len(kept) == 0 {
			continue
		}
		var m map[string]json.RawMessage
		if decodeJSON(raw, &m) != nil {
			out = append(out, raw)
			continue
		}
		m["content"], _ = json.Marshal(kept)
		nb, err := json.Marshal(m)
		if err != nil {
			return body
		}
		out = append(out, nb)
	}
	if !changed {
		return body
	}
	q["messages"], _ = json.Marshal(out)
	b, err := json.Marshal(q)
	if err != nil {
		return body
	}
	return b
}

func withoutForeignThinking(p provider.Provider, body []byte) []byte {
	if !bodyHas(body, `"signature"`) && !thinkingTyped(body) {
		return body
	}
	model := modelOf(body)
	if anthropicReplaysThinking(p.VendorHost(), model) || p.VendorHost() != "api.anthropic.com" && !anthropicModel.MatchString(model) {
		return body
	}
	return withoutThinkingBlocks(body, func(_, _ int, b gjson.Result) bool {
		if b.Get("type").String() != "thinking" {
			return false
		}
		sig := b.Get("signature").String()
		return strings.TrimSpace(sig) == "" || deepseekSignature.MatchString(sig)
	})
}

// thinkingTyped is a body with a thinking block in it, for one that says
// no signature at all.
func thinkingTyped(body []byte) bool { return bodyHasValue(body, `"type"`, `"thinking"`) }

// deepseekSignature is the signature DeepSeek's Anthropic endpoint gives
// its thinking: the reply's id, a UUID.
var deepseekSignature = lazyre.New(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
