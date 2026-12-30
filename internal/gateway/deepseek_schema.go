package gateway

import (
	"strings"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// deepseekToolPatterns normalizes the ECMAScript null escape \0 in tool schemas
// to the Unicode escape \u0000. DeepSeek's schema validator rejects \0 with:
// "Invalid schema for function ... is not a 'regex'".
func deepseekToolPatterns(p provider.Provider, to provider.Protocol, body []byte) []byte {
	if p.VendorPreset() != "deepseek" && provider.HostOf(p.Base(to)) != "api.deepseek.com" && p.VendorHost() != "api.deepseek.com" {
		return body
	}
	if !bodyHas(body, `\\0`) {
		return body
	}
	return toolPatterns(body, unicodeNullEscape)
}

// toolPatterns is body with fix applied to every "pattern" of its tools'
// schemas, each spliced in place so the rest of the body stays byte for
// byte as it came.
func toolPatterns(body []byte, fix func(string) string) []byte {
	var edits []rawEdit
	w := schemaWalk{keyword: func(_, key, v gjson.Result) bool {
		if key.Str == "pattern" && v.Type == gjson.String && v.Index > 0 {
			if norm := fix(v.Str); norm != v.Str {
				edits = append(edits, rawEdit{v.Index, v.Index + len(v.Raw), v.Raw, bytesStr(rawJSON(norm))})
			}
		}
		return true
	}}
	eachToolSchema(body, w.walk)
	return spliceValues(body, edits)
}

func unicodeNullEscape(pattern string) string {
	var out strings.Builder
	for i := 0; i < len(pattern); i++ {
		if pattern[i] != '\\' || i+1 == len(pattern) {
			out.WriteByte(pattern[i])
			continue
		}
		next := pattern[i+1]
		// A pair of backslashes is literal; an octal escape has its own
		// meaning and must not be shortened to a null character.
		if next == '0' && (i+2 == len(pattern) || pattern[i+2] < '0' || pattern[i+2] > '9') {
			out.WriteString(`\u0000`)
		} else {
			out.WriteByte('\\')
			out.WriteByte(next)
		}
		i++
	}
	return out.String()
}

// deepseekModel is whether id, the model as the body going upstream names
// it, is one of DeepSeek's, under whatever prefix a relay or router gives
// it (deepseek/deepseek-v4.1, openrouter's deepseek/…). DeepSeek's quirks
// are DeepSeek's whoever serves them: a relay that upstream-validates
// like DeepSeek carries a DeepSeek model's name (#5030, #4852).
func deepseekModel(id string) bool {
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	return strings.HasPrefix(strings.ToLower(id), "deepseek")
}

// deepseekTokenField names a chat request's reply length max_tokens, the
// field DeepSeek's chat API reads: it has no max_completion_tokens and
// ignores one, so a client that asks OpenAI's way (DSH's pi-ai with a
// custom provider) got DeepSeek's default, 8K without thinking (#2355).
// It is DeepSeek's API whoever serves a DeepSeek model: on a relay's own
// domain the model named in the body tells (#5030, NOMOAX), as Grok's
// schema quirk is told by its model (grokModel). Only the key is renamed,
// in place, so the rest of the body keeps its bytes. A request that names
// max_tokens too goes as it is, since DeepSeek reads that one. Another
// vendor's chat API is left alone: OpenAI's and Azure's want
// max_completion_tokens. So are OpenCode Zen and Go, which serve DeepSeek's
// models behind their own gateway: OpenCode 2.4.4 asks every model there
// with max_completion_tokens (packages/ai/src/protocols/openai-chat.ts,
// detectMaxTokensField names max_tokens for DeepSeek's own provider and
// deepseek.com, not opencode.ai), and the body openCodeChatBody shapes as
// OpenCode's goes with it, not renamed after. Cloudflare Workers AI's older
// models name max_tokens alone too, and give 256 without it
// (Provider.CloudflareShort).
func deepseekTokenField(p provider.Provider, to provider.Protocol, model string, body []byte) []byte {
	if provider.OpenCodeURL(p.Base(to)) {
		return body
	}
	if to != provider.Chat || p.VendorPreset() != "deepseek" && provider.HostOf(p.Base(to)) != "api.deepseek.com" && p.VendorHost() != "api.deepseek.com" && !deepseekModel(model) && !p.CloudflareShort(model) {
		return body
	}
	if !bodyHas(body, `"max_completion_tokens"`) || topGet(body, "max_tokens").Exists() {
		return body
	}
	return withTopKeyRenamed(body, "max_completion_tokens", "max_tokens")
}
