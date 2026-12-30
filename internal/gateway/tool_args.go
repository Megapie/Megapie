package gateway

import (
	"bytes"
	"encoding/json"
	"strconv"

	"github.com/yetone/magpie/internal/provider"
)

// Tool arguments can split anywhere, even between a backslash and the
// following r (#4256). The event shape identifies a delta, not its text.
type argTidy struct {
	proto              provider.Protocol
	stitched, integers bool
	buf                stageBuf
	calls              map[string]*argStream
	texts              map[string]*crBytes
	looked             int // bytes searched for line ends and call markers (#5282)
}

type argStream struct {
	cr   crDropper
	nums wholeNums
}

func (t *argTidy) write(b []byte) []byte {
	t.looked += len(b)
	return t.buf.writeLines(b, t.lines)
}

func (t *argTidy) flush() []byte {
	return t.lines(t.buf.take())
}

func (t *argTidy) whole(b []byte) []byte {
	if !t.carries(b) {
		return b
	}
	return spliceValues(b, t.edit(nil, b, b))
}

// carries is whether b may carry a call's arguments.
func (t *argTidy) carries(b []byte) bool {
	has := func(marker string) bool {
		t.looked += len(b)
		return bodyHas(b, marker)
	}
	switch t.proto {
	case provider.Responses:
		return has("function_call") || t.stitched && has("custom_tool_call")
	case provider.Chat:
		return has(`"tool_calls"`)
	case provider.Anthropic:
		return has(`"tool_use"`) || has(`"input_json_delta"`) || len(t.calls) > 0 && has(`"content_block_stop"`)
	}
	return false
}

func (t *argTidy) lines(b []byte) []byte {
	if !t.carries(b) {
		return b
	}
	var edits []rawEdit
	for rest := b; len(rest) > 0; {
		line := nextLine(rest)
		rest = rest[len(line):]
		if data, ok := bytes.CutPrefix(line, []byte("data:")); ok && t.carries(data) {
			edits = t.edit(edits, b, trimJSON(data))
		}
	}
	return spliceValues(b, edits)
}

func (t *argTidy) edit(edits []rawEdit, body, data []byte) []rawEdit {
	if t.proto == provider.Responses {
		return t.responseEdits(edits, body, data)
	}
	var ev map[string]any
	if decodeNumbers(data, &ev) != nil || ev == nil {
		return edits
	}
	var changed bool
	switch t.proto {
	case provider.Chat:
		changed = t.chat(ev)
	case provider.Anthropic:
		changed = t.anthropic(ev)
	}
	if !changed {
		return edits
	}
	nb, err := marshalPlain(ev)
	if err != nil {
		return edits
	}
	return replaceValue(edits, body, data, bytesStr(nb))
}

func (t *argTidy) arguments(s string) string {
	if t.stitched {
		s = dropCR(s)
	}
	if t.integers {
		s = wholeArgs(s)
	}
	return s
}

func (t *argTidy) delta(key string) func(string) string {
	return func(s string) string {
		if t.calls == nil {
			t.calls = make(map[string]*argStream)
		}
		a := t.calls[key]
		if a == nil {
			a = &argStream{}
			t.calls[key] = a
		}
		if t.stitched {
			s = a.cr.write(s)
		}
		if t.integers {
			s = a.nums.feed(s)
		}
		return s
	}
}

func (t *argTidy) rawText(key string) *crBytes {
	if t.texts == nil {
		t.texts = map[string]*crBytes{}
	}
	d := t.texts[key]
	if d == nil {
		d = &crBytes{}
		t.texts[key] = d
	}
	return d
}

// set writes m[k], a string of arguments, through f, and says whether it
// changed.
func set(m map[string]any, k string, f func(string) string) bool {
	s, ok := m[k].(string)
	if !ok {
		return false
	}
	if out := f(s); out != s {
		m[k] = out
		return true
	}
	return false
}

// A Responses reply can contain a single call beside megabytes of text
// and images. Only the argument strings participate in normalization.
func (t *argTidy) responseEdits(edits []rawEdit, body, data []byte) []rawEdit {
	var ev map[string]json.RawMessage
	if decodeJSONView(data, &ev) != nil || ev == nil {
		return edits
	}
	edit := func(raw []byte, f func(string) string) {
		if s, ok := unquoteJSON(raw); ok {
			if out := f(s); out != s {
				edits = replaceValue(edits, body, raw, bytesStr(rawJSON(out)))
			}
		}
	}
	item := func(it []byte) {
		typ := memberOrNil(it, "type")
		switch {
		case jsonStringIs(typ, "function_call"):
			edit(memberOrNil(it, "arguments"), t.arguments)
		case t.stitched && jsonStringIs(typ, "custom_tool_call"):
			edit(memberOrNil(it, "input"), dropRawCR)
		}
	}
	item(ev["item"])
	typ, _ := unquoteJSON(ev["type"])
	switch typ {
	case "response.function_call_arguments.delta":
		edit(ev["delta"], t.delta(callKeyOf(ev)))
	case "response.custom_tool_call_input.delta":
		if t.stitched {
			edit(ev["delta"], t.rawText(callKeyOf(ev)).write)
		}
	case "response.function_call_arguments.done":
		delete(t.calls, callKeyOf(ev))
		edit(ev["arguments"], t.arguments)
	case "response.custom_tool_call_input.done":
		delete(t.texts, callKeyOf(ev))
		if t.stitched {
			edit(ev["input"], dropRawCR)
		}
	}
	if res := ev["response"]; len(res) != 0 && res[0] == '{' {
		eachObject(memberOrNil(res, "output"), item)
	} else if jsonStringIs(ev["object"], "response") {
		eachObject(ev["output"], item)
	}
	return edits
}

func callKeyOf(ev map[string]json.RawMessage) string {
	if id, _ := unquoteJSON(ev["item_id"]); id != "" {
		return id
	}
	return "#" + jsonText(ev["output_index"])
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (t *argTidy) chat(ev map[string]any) bool {
	changed := false
	choices, _ := ev["choices"].([]any)
	for _, c := range choices {
		cm, _ := c.(map[string]any)
		if cm == nil {
			continue
		}
		// a stream's delta, its arguments in pieces by the call's index
		if d, _ := cm["delta"].(map[string]any); d != nil {
			calls, _ := d["tool_calls"].([]any)
			for j, tc := range calls {
				tm, _ := tc.(map[string]any)
				fn, _ := tm["function"].(map[string]any)
				if fn == nil {
					continue
				}
				idx := jsonText(tm["index"])
				if tm["index"] == nil {
					idx = strconv.Itoa(j)
				}
				if set(fn, "arguments", t.delta(jsonText(cm["index"])+"/"+idx)) {
					changed = true
				}
			}
		}
		// a whole reply's message
		if m, _ := cm["message"].(map[string]any); m != nil {
			calls, _ := m["tool_calls"].([]any)
			for _, tc := range calls {
				tm, _ := tc.(map[string]any)
				if fn, _ := tm["function"].(map[string]any); fn != nil && set(fn, "arguments", t.arguments) {
					changed = true
				}
			}
		}
	}
	return changed
}

func (t *argTidy) anthropic(ev map[string]any) bool {
	changed := false
	// a whole reply's tool_use blocks, their input an object
	block := func(b map[string]any) {
		if b == nil || b["type"] != "tool_use" || b["input"] == nil {
			return
		}
		in, err := marshalPlain(b["input"])
		if err != nil {
			return
		}
		if out := t.arguments(string(in)); out != string(in) {
			b["input"] = json.RawMessage(out)
			changed = true
		}
	}
	content, _ := ev["content"].([]any)
	for _, c := range content {
		cm, _ := c.(map[string]any)
		block(cm)
	}
	cb, _ := ev["content_block"].(map[string]any)
	block(cb)
	// a stream's input, in pieces by the block's index
	if ev["type"] == "content_block_delta" {
		if d, _ := ev["delta"].(map[string]any); d != nil && d["type"] == "input_json_delta" {
			if set(d, "partial_json", t.delta(jsonText(ev["index"]))) {
				changed = true
			}
		}
	}
	if ev["type"] == "content_block_stop" {
		delete(t.calls, jsonText(ev["index"]))
	}
	return changed
}
