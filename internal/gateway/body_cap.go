package gateway

import (
	"encoding/json"

	"strings"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// capImage is one image of a request's history: where its JSON object sits
// and what it is replaced with.
type capImage struct {
	at, end int
	with    string
}

// historyOf is where a protocol's conversation sits in its body.
func historyOf(to provider.Protocol) string {
	switch to {
	case provider.Responses:
		return "input"
	case provider.Gemini:
		return "contents"
	}
	return "messages"
}

func imageWithText(to provider.Protocol, part gjson.Result, said string) string {
	text, _ := json.Marshal(said)
	switch to {
	case provider.Responses:
		if part.Get("type").String() == "input_image" {
			return `{"type":"input_text","text":` + string(text) + `}`
		}
	case provider.Chat:
		if t := part.Get("type").String(); t == "image_url" || t == "input_image" {
			return `{"type":"text","text":` + string(text) + `}`
		}
	case provider.Anthropic:
		if part.Get("type").String() == "image" {
			return `{"type":"text","text":` + string(text) + `}`
		}
	case provider.Gemini:
		for _, k := range []string{"inlineData", "inline_data"} {
			d := part.Get(k)
			mt := d.Get("mimeType").String() + d.Get("mime_type").String()
			if d.IsObject() && strings.HasPrefix(mt, "image/") {
				return `{"text":` + string(text) + `}`
			}
		}
	}
	return ""
}

// latestUser is the index of the history's latest user message: one the
// user wrote, not a tool's results (Anthropic's tool_result blocks,
// Gemini's functionResponse parts, Responses' function_call_output), nor
// Codex's compaction prompt that codexCompact puts last. -1 for none.
func latestUser(to provider.Protocol, items []gjson.Result) int {
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Get("role").String() != "user" {
			continue
		}
		if to == provider.Responses && it.Get("type").Exists() && it.Get("type").String() != "message" {
			continue
		}
		content := it.Get("content")
		if to == provider.Gemini {
			content = it.Get("parts")
		}
		said, own := "", !content.IsArray()
		if !content.IsArray() {
			said = content.String()
		}
		content.ForEach(func(_, part gjson.Result) bool {
			switch {
			case part.Get("type").String() == "tool_result" || part.Get("functionResponse").Exists() || part.Get("function_response").Exists():
			default:
				own = true
				said += part.Get("text").String()
			}
			return true
		})
		if own && strings.TrimSpace(said) != strings.TrimSpace(codexCompactPrompt) {
			return i
		}
	}
	return -1
}

func bodyImages(to provider.Protocol, body []byte, all bool, said string) []capImage {
	var out []capImage
	historyParts(to, body, historyOf(to), all, func(v gjson.Result) {
		end := v.Index + len(v.Raw)
		if v.Index > 0 && end <= len(body) && string(body[v.Index:end]) == v.Raw {
			out = append(out, capImage{at: v.Index, end: end, with: imageWithText(to, v, said)})
		}
	})
	return out
}

// historyParts calls fn with each image part of the history at path in
// body, read as kind's parts are, oldest first, wherever it sits in an
// item (a tool's result's images too); the latest user message's only
// with all.
func historyParts(kind provider.Protocol, body []byte, path string, all bool, fn func(part gjson.Result)) {
	var items []gjson.Result
	getIn(body, path).ForEach(func(_, it gjson.Result) bool {
		items = append(items, it)
		return true
	})
	keep := latestUser(kind, items)
	var walk func(v gjson.Result, depth int)
	walk = func(v gjson.Result, depth int) {
		if depth > 6 || !v.IsObject() && !v.IsArray() {
			return
		}
		if v.IsObject() && imageWithText(kind, v, "") != "" {
			fn(v)
			return
		}
		v.ForEach(func(_, c gjson.Result) bool {
			walk(c, depth+1)
			return true
		})
	}
	for i, it := range items {
		if i != keep || all {
			walk(it, 0)
		}
	}
}
