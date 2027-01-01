package gateway

import (
	"bytes"

	"encoding/json"

	"strings"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

func knownDisplay(d string) bool { return d == "summarized" || d == "omitted" }

// withoutForeignDisplay is body without thinking.display when its model
// isn't a Claude. display says how Claude shows its thinking (summarized,
// omitted), and only Anthropic's models read it; pi-ai, DeepSeek Harness's
// client, asks display "summarized" with the budget of every model it
// takes to reason, and Alibaba Cloud's Anthropic endpoint (Bailian, its
// Coding Plan) turned the request away with a 400 for a Qwen model
// (StudyingPython on X). A model named as a Claude however a relay spells
// it (claudeVersionOf), or with "claude" anywhere in its name, keeps the
// display it was asked, and so does a body that names no model. The
// user's own fields for the provider go on after this, so a display they
// put there themselves is sent.
func withoutForeignDisplay(body []byte) []byte {
	if !bodyHas(body, `"display"`) || !topGet(body, "thinking").Get("display").Exists() {
		return body
	}
	if !foreignDisplay(modelOf(body)) {
		return body
	}
	return withDisplay(body, true)
}

// foreignDisplay says a body naming model m has its thinking.display
// taken out (withoutForeignDisplay): m names no Claude, however a relay
// spells it.
func foreignDisplay(m string) bool {
	_, _, claude := claudeVersionOf(m)
	return !claude && m != "" && !strings.Contains(strings.ToLower(m), "claude")
}

// withDisplay is body with thinking.display left out, or (not all) only a
// value beyond summarized and omitted: "highlights" as "summarized", the
// thinking still shown; "updates", or any other, left out, as Claude Code
// itself sends it again.
func withDisplay(body []byte, all bool) []byte {
	return rewriteTopMember(body, "thinking", func(raw []byte) ([]byte, bool) {
		return thinkingDisplayCut(raw, all)
	})
}

// thinkingDisplayCut is withDisplay's thinking for raw, the thinking
// object as it came; false when it stays as it is.
func thinkingDisplayCut(raw []byte, all bool) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var t map[string]any
	if dec.Decode(&t) != nil || t == nil {
		return nil, false
	}
	d, _ := t["display"].(string)
	switch {
	case all:
		delete(t, "display")
	case knownDisplay(d):
		return nil, false
	case d == "highlights":
		t["display"] = "summarized"
	default:
		delete(t, "display")
	}
	out, err := marshalPlain(t)
	return out, err == nil
}

// emptyContent is a message's content with nothing in it: missing, "", or
// [] (or text blocks with no text).
func emptyContent(c gjson.Result) bool {
	switch {
	case !c.Exists() || c.Type == gjson.Null:
		return true
	case c.Type == gjson.String:
		return c.String() == ""
	case c.IsArray():
		empty := true
		c.ForEach(func(_, b gjson.Result) bool {
			empty = b.Get("type").String() == "text" && b.Get("text").String() == ""
			return empty
		})
		return empty
	}
	return false
}

// deferredBlock is a message block of Claude Code's deferred tools.
func deferredBlock(typ string) bool {
	return typ == "tool_addition" || typ == "tool_removal" || typ == "tool_reference"
}

// msgRefs is a message with a tool_result holding a tool_reference.
func msgRefs(m gjson.Result) bool {
	found := false
	m.Get("content").ForEach(func(_, b gjson.Result) bool {
		found = b.Get("type").String() == "tool_result" && holdsRef(b.Get("content"))
		return !found
	})
	return found
}

// msgDeferred is a message with a deferred-tool block, or a tool_result
// holding a tool_definition (hasDeferredTools, for one message).
func msgDeferred(m gjson.Result) bool {
	found := false
	m.Get("content").ForEach(func(_, b gjson.Result) bool {
		found = deferredBlock(b.Get("type").String()) ||
			b.Get("type").String() == "tool_result" && strings.Contains(b.Get("content").Raw, `"tool_definition"`)
		return !found
	})
	return found
}

// hasDeferredTools is a request with a deferred-tool block in a message's
// content, or with a tool_definition in a tool_result's — the ToolSearch
// answer of newer Claude Code builds, which an endpoint that refuses the
// blocks refuses there too (#5404). A tool_reference inside a tool_result
// (ToolSearch's older answer) is not one.
func hasDeferredTools(body []byte) bool {
	if !bodyHas(body, `"tool_addition"`) && !bodyHas(body, `"tool_removal"`) && !bodyHas(body, `"tool_reference"`) && !bodyHas(body, `"tool_definition"`) {
		return false
	}
	found := false
	getIn(body, "messages").ForEach(func(_, m gjson.Result) bool {
		found = msgDeferred(m)
		return !found
	})
	return found
}

// withoutDeferredTools is body without the deferred-tool blocks in its
// messages, and without a message they leave empty. Definitions carried
// only inline join the request's own tools list; a definition already on
// that list wins. A tool_result's tool_reference stays: it is
// the tool's answer, and Kimi and DeepSeek take it. A tool_definition in
// a tool_result's content (a ToolSearch answer carrying the definition
// itself, #5404) joins the tools as its block goes as the reference a
// tool_result takes. A body with none is sent as it was.
func withoutDeferredTools(body []byte) []byte {
	if !hasDeferredTools(body) {
		return body
	}
	var v struct {
		Messages []json.RawMessage `json:"messages"`
		Tools    []json.RawMessage `json:"tools"`
	}
	if decodeJSONView(body, &v) != nil {
		return body
	}
	have := make(map[string]bool, len(v.Tools))
	for _, tool := range v.Tools {
		have[topGet(tool, "name").String()] = true
	}
	tools := v.Tools
	out := make([]json.RawMessage, 0, len(v.Messages))
	for _, raw := range v.Messages {
		c := topGet(raw, "content")
		if !c.IsArray() {
			out = append(out, raw)
			continue
		}
		var kept []json.RawMessage
		changed := false
		for _, b := range c.Array() {
			if b.Get("type").String() == "tool_addition" && b.Get("tool.type").String() == "tool_definition" {
				def := b.Get("tool.definition")
				if name := def.Get("name"); def.IsObject() && name.Type == gjson.String && name.String() != "" && !have[name.String()] {
					tools = append(tools, json.RawMessage(def.Raw))
					have[name.String()] = true
				}
			}
			if b.Get("type").String() == "tool_result" && strings.Contains(b.Get("content").Raw, `"tool_definition"`) {
				// a ToolSearch answer carrying the definition itself: the
				// definition joins the tools and the block goes as the
				// reference the result takes (#5404)
				if fixed, added := resultDefinitionRef(b, have); fixed != nil {
					tools = append(tools, added...)
					kept = append(kept, fixed)
					changed = true
					continue
				}
			}
			if !deferredBlock(b.Get("type").String()) {
				kept = append(kept, json.RawMessage(b.Raw))
			}
		}
		if !changed && len(kept) == len(c.Array()) {
			out = append(out, raw)
			continue
		}
		if len(kept) == 0 {
			continue // it said only that tools came or went
		}
		var m map[string]json.RawMessage
		if decodePart(raw, &m, shareRaw) != nil {
			return body
		}
		content, err := marshalPlain(kept)
		if err != nil {
			return body
		}
		m["content"] = content
		b, err := marshalPlain(m)
		if err != nil {
			return body
		}
		out = append(out, b)
	}
	fields := map[string]any{"messages": out}
	if len(tools) != len(v.Tools) {
		fields["tools"] = tools
	}
	return withFields(body, fields)
}

// resultDefinitionRef is a tool_result whose content carries a
// tool_definition, the ToolSearch answer of newer Claude Code builds: each
// definition joins the request's tools (have dedupes by name) and the
// block goes back as the tool_reference a tool_result's content takes.
// DeepSeek's Anthropic endpoint refuses the definition there with
// "unknown variant `tool_definition`, expected `tool_reference`", and a
// reference only once the tool is on the tools list (#5404, a 2026-11-05
// check against api.deepseek.com). nil when the result can't be read, or
// a definition in it has no name: it goes as it came.
func resultDefinitionRef(b gjson.Result, have map[string]bool) (json.RawMessage, []json.RawMessage) {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(b.Raw), &m) != nil {
		return nil, nil
	}
	content := b.Get("content")
	if !content.IsArray() {
		return nil, nil
	}
	var added []json.RawMessage
	items := make([]json.RawMessage, 0, len(content.Array()))
	for _, item := range content.Array() {
		if item.Get("type").String() != "tool_definition" {
			items = append(items, json.RawMessage(item.Raw))
			continue
		}
		def := item.Get("definition")
		name := def.Get("name").String()
		if name == "" {
			return nil, nil // a definition without a name: the result goes as it came
		}
		if def.IsObject() && !have[name] {
			added = append(added, json.RawMessage(def.Raw))
			have[name] = true
		}
		ref, err := marshalPlain(map[string]string{"type": "tool_reference", "tool_name": name})
		if err != nil {
			return nil, nil
		}
		items = append(items, ref)
	}
	cb, err := marshalPlain(items)
	if err != nil {
		return nil, nil
	}
	m["content"] = cb
	out, err := marshalPlain(m)
	if err != nil {
		return nil, nil
	}
	return out, added
}

// toolLoadedText is what a model is told of a tool ToolSearch loaded, where
// the tool_reference that names it can't go as it is.
func toolLoadedText(name string) string {
	return "Tool " + name + " is loaded and can be called now."
}

// toolRefs are the tools a tool_result's content names in tool_reference
// blocks, as Claude Code's ToolSearch answers, in their order.
func toolRefs(content json.RawMessage) []string {
	if !bodyHas(content, `"tool_reference"`) {
		return nil
	}
	var names []string
	gjson.ParseBytes(content).ForEach(func(_, b gjson.Result) bool {
		if n := b.Get("tool_name").String(); b.Get("type").String() == "tool_reference" && n != "" {
			names = append(names, n)
		}
		return true
	})
	return names
}

// hasResultRefs is a request with a tool_reference block in a
// tool_result's content.
func hasResultRefs(body []byte) bool {
	if !bodyHas(body, `"tool_reference"`) {
		return false
	}
	found := false
	getIn(body, "messages").ForEach(func(_, m gjson.Result) bool {
		found = msgRefs(m)
		return !found
	})
	return found
}

// holdsRef is a tool_result's content with a tool_reference block in it.
func holdsRef(c gjson.Result) bool {
	if !c.IsArray() || !strings.Contains(c.Raw, `"tool_reference"`) {
		return false
	}
	found := false
	c.ForEach(func(_, b gjson.Result) bool {
		found = b.Get("type").String() == "tool_reference"
		return !found
	})
	return found
}

// withRefsAsText is body with each tool_reference block in a tool_result's
// content as a text block saying the tool is loaded (toolLoadedText), and
// the tools they name without defer_loading, offered from the start as the
// endpoint can't load them by reference. The tool_use/tool_result pairing
// stays. A body with none is sent as it was.
func withRefsAsText(body []byte) []byte {
	if !hasResultRefs(body) {
		return body
	}
	var v struct {
		Messages []json.RawMessage `json:"messages"`
		Tools    []json.RawMessage `json:"tools"`
	}
	if decodeJSONView(body, &v) != nil {
		return body
	}
	named := map[string]bool{}
	out := make([]json.RawMessage, 0, len(v.Messages))
	for _, raw := range v.Messages {
		c := topGet(raw, "content")
		if !c.IsArray() {
			out = append(out, raw)
			continue
		}
		changed := false
		blocks := make([]json.RawMessage, 0, len(c.Array()))
		for _, b := range c.Array() {
			rc := b.Get("content")
			if b.Get("type").String() != "tool_result" || !holdsRef(rc) {
				blocks = append(blocks, json.RawMessage(b.Raw))
				continue
			}
			content := make([]json.RawMessage, 0, len(rc.Array()))
			for _, r := range rc.Array() {
				if r.Get("type").String() != "tool_reference" {
					content = append(content, json.RawMessage(r.Raw))
					continue
				}
				name := r.Get("tool_name").String()
				if name == "" {
					continue // names nothing to say
				}
				named[name] = true
				t, err := marshalPlain(map[string]string{"type": "text", "text": toolLoadedText(name)})
				if err != nil {
					return body
				}
				content = append(content, t)
			}
			var m map[string]json.RawMessage
			if decodePart([]byte(b.Raw), &m, shareRaw) != nil {
				return body
			}
			cb, err := marshalPlain(content)
			if err != nil {
				return body
			}
			m["content"] = cb
			nb, err := marshalPlain(m)
			if err != nil {
				return body
			}
			blocks = append(blocks, nb)
			changed = true
		}
		if !changed {
			out = append(out, raw)
			continue
		}
		var m map[string]json.RawMessage
		if decodePart(raw, &m, shareRaw) != nil {
			return body
		}
		cb, err := marshalPlain(blocks)
		if err != nil {
			return body
		}
		m["content"] = cb
		nb, err := marshalPlain(m)
		if err != nil {
			return body
		}
		out = append(out, nb)
	}
	fields := map[string]any{"messages": out}
	toolsChanged := false
	tools := make([]json.RawMessage, 0, len(v.Tools))
	for _, t := range v.Tools {
		if !named[topGet(t, "name").String()] || !topGet(t, "defer_loading").Exists() {
			tools = append(tools, t)
			continue
		}
		var m map[string]json.RawMessage
		if decodePart(t, &m, shareRaw) != nil {
			return body
		}
		delete(m, "defer_loading")
		nt, err := marshalPlain(m)
		if err != nil {
			return body
		}
		tools = append(tools, nt)
		toolsChanged = true
	}
	if toolsChanged {
		fields["tools"] = tools
	}
	return withFields(body, fields)
}

// placeholderTool is the tool Claude Code keeps on the list while tool
// search is on: "Reserved placeholder that keeps deferred tool loading
// active; never call this tool.", marked defer_loading. Only an endpoint
// that loads tools in place reads it so.
const placeholderTool = "DeferredToolPlaceholder"

// declaresDeferred is a provider sent Claude Code's deferred tools
// declared (withToolsDeclared) on its Anthropic API: a plugin's whose
// config hook doesn't say its upstream takes them in place (#7350). A
// plugin speaks Messages to magpie whatever its vendor reads, and one
// that writes the tools into its vendor's prompt (Devin's) is never
// refused for them, so no refusal could teach magpie.
func declaresDeferred(p provider.Provider, to provider.Protocol) bool {
	return to == provider.Anthropic && p.IsPlugin() && !p.PluginTakesDeferred()
}

// withToolsDeclared is body with Claude Code's deferred tools declared, as
// a translated route declares them: every tool on the list without
// defer_loading, the placeholder left out, a definition carried inline (a
// tool_addition's, a ToolSearch answer's) on the list, the deferred-tool
// blocks out, and a tool_result's tool_reference as the text saying the
// tool is loaded (toolLoadedText). Each tool a search loads changes the
// list, as it does on a Chat route. A body with none is sent as it was.
func withToolsDeclared(body []byte) []byte {
	body = withRefsAsText(withoutDeferredTools(body))
	if !bodyHas(body, `"defer_loading"`) && !bodyHas(body, `"`+placeholderTool+`"`) {
		return body
	}
	var v struct {
		Tools []json.RawMessage `json:"tools"`
	}
	if decodeJSONView(body, &v) != nil || len(v.Tools) == 0 {
		return body
	}
	tools := make([]json.RawMessage, 0, len(v.Tools))
	changed := false
	for _, t := range v.Tools {
		if topGet(t, "name").String() == placeholderTool {
			changed = true
			continue
		}
		if !topGet(t, "defer_loading").Exists() {
			tools = append(tools, t)
			continue
		}
		var m map[string]json.RawMessage
		if decodePart(t, &m, shareRaw) != nil {
			return body
		}
		delete(m, "defer_loading")
		nt, err := marshalPlain(m)
		if err != nil {
			return body
		}
		tools = append(tools, nt)
		changed = true
	}
	if !changed {
		return body
	}
	if len(tools) == 0 {
		// only the placeholder was offered: no tools at all, and no
		// tool_choice naming one
		return withoutFields(body, "tools", "tool_choice")
	}
	return withFields(body, map[string]any{"tools": tools})
}

// deferredOutUpFront is a provider sent no deferred-tool block from the
// first ask (withoutDeferredTools), as forwardOnce sends it: Kimi's
// Anthropic endpoint turns the whole request away with a 400 that names
// nothing to learn from (#2042), Alibaba Cloud's DashScope / Bailian
// Anthropic endpoints answer with a generic 400 "Request body format
// invalid" (#7776), DeepSeek's own takes a tool_addition at no position
// (#5404), and OpenCode's DeepSeek route hides the refusal behind a 422
// "Endpoint is unavailable.".
func deferredOutUpFront(p provider.Provider, to provider.Protocol, body []byte) bool {
	return isKimi(p, to) || dashScope(p) && to == provider.Anthropic || isDeepSeekAnthropic(p, to) || p.IsOpenCode() && strings.Contains(strings.ToLower(modelOf(body)), "deepseek")
}
