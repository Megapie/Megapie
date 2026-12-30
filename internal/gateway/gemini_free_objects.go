package gateway

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// A tool parameter that is an object of any fields — {"type":"object"},
// no properties — has no form in the Schema object Google's function
// declarations take (`parameters`), and a Gemini model asked through
// one fills it with what it can't say: Hermes Agent's tool_call bridge,
// whose calls[].arguments is such an object, reached Hermes with the
// nested objects in it cut to strings ("boundary":"{strategy:") or made
// booleans ("workspace":true), through a relay's chat completions to
// gemini-4-hydrogen (#7363, @JNDliuliuM on X); Copilot's Gemini, which
// is given properties {} for it (copilot_gemini_shapes.go), answered
// every such call with "arguments":{} (probed live, gemini-4-hydrogen
// and gemini-4-argon). Whoever relays a Chat, Responses or Messages body
// to Gemini turns its schemas into that Schema object, so it is keyed on
// the model, not the provider, as geminiToolTypes is. Google's own
// Gemini API, Vertex AI and Code Assist are sent parametersJsonSchema,
// which takes JSON Schema whole, and their bodies aren't walked.
//
// Such a parameter, under the root, goes to a Gemini model as a string
// holding the object as JSON text, which the model writes whole (the same
// probe: every nested object kept), and the call's arguments reach the
// client with that string read back into the object at the same place.
// Only a string there that is a JSON object is read back: anything else
// the model wrote goes as it came. The root, an array's items and
// properties are walked; a union, a $ref and what is under them are left
// as they came. Every other model's request and reply go as they came.
//
// An unconstrained parameter ({} or annotations alone, as agy's lazy MCP
// Arguments) also needs JSON text. Its text may hold any JSON value, with
// a JSON string's quotes included so "42" stays a string when read back
// (#9073).

// freeObjectHint is what a free object's description is told beside its
// own, so the model writes JSON text in the string.
const freeObjectHint = "A JSON object, written as JSON text."

// freeValueHint is freeObjectHint for an unconstrained parameter, whose
// text may hold any JSON value.
const freeValueHint = "A JSON value, written as JSON text. Include the quotes of a JSON string."

// freeValue is an unconstrained schema with only annotations. A Gemini
// relay needs a string type for it, and its value is carried as JSON text
// so an object in agy's lazy MCP Arguments reaches the client whole (#9073).
func freeValue(s gjson.Result) bool {
	if !s.IsObject() {
		return false
	}
	free := true
	s.ForEach(func(k, _ gjson.Result) bool {
		switch k.String() {
		case "$schema", "title", "description", "$comment", "examples", "deprecated", "readOnly", "writeOnly":
		default:
			free = false
		}
		return free
	})
	return free
}

// freeObject is whether schema s is an object of any fields: typed
// object, with no properties to fill, and more fields not ruled out.
func freeObject(s gjson.Result) bool {
	if !s.IsObject() || s.Get("type").String() != "object" || s.Get("type").Type != gjson.String {
		return false
	}
	if p := s.Get("properties"); p.Exists() && (!p.IsObject() || len(p.Map()) > 0) {
		return false
	}
	if s.Get("additionalProperties").Type == gjson.False {
		return false // no field at all: {} is all it can be
	}
	for _, k := range []string{"patternProperties", "anyOf", "oneOf", "allOf", `\$ref`, "enum", "const", "not", "if"} {
		if s.Get(k).Exists() {
			return false
		}
	}
	return true
}

// freeObjectSpot is a free object in a tool schema: where it is in the
// arguments (property names, "[]" for each of an array's items) and the
// node itself.
type freeObjectSpot struct {
	path      []string
	node      gjson.Result
	jsonValue bool
}

// freeArgPath keeps the original schema's value kind beside the path:
// an object schema accepts objects, an unconstrained schema any JSON value.
type freeArgPath struct {
	keys      []string
	jsonValue bool
}

// freeObjectSpots lists free objects and unconstrained values under a
// tool's root schema.
func freeObjectSpots(root gjson.Result) []freeObjectSpot {
	var out []freeObjectSpot
	var walk func(s gjson.Result, path []string, depth int)
	visit := func(s gjson.Result, path []string, depth int) {
		jsonValue := freeValue(s)
		if jsonValue || freeObject(s) {
			out = append(out, freeObjectSpot{append([]string(nil), path...), s, jsonValue})
			return
		}
		walk(s, path, depth+1)
	}
	walk = func(s gjson.Result, path []string, depth int) {
		if !s.IsObject() || depth > 32 {
			return
		}
		s.Get("properties").ForEach(func(name, sub gjson.Result) bool {
			visit(sub, append(path, name.String()), depth)
			return true
		})
		if items := s.Get("items"); items.IsObject() {
			visit(items, append(path, "[]"), depth)
		}
	}
	walk(root, nil, 0)
	return out
}

// geminiFreeObjects is body with each free object under its tools' roots
// declared as a string of JSON text, for a Gemini model.
func geminiFreeObjects(body []byte) []byte {
	tools := topGet(body, "tools")
	if !tools.IsArray() || tools.Index <= 0 {
		return body
	}
	type cut struct {
		from, to int
		raw      string
	}
	var cuts []cut
	tools.ForEach(func(_, tool gjson.Result) bool {
		for _, at := range []string{"function.parameters", "parameters", "input_schema"} {
			root := tool.Get(at)
			if !root.IsObject() {
				continue
			}
			for _, sp := range freeObjectSpots(root) {
				n := sp.node
				if n.Index <= 0 || n.Index+len(n.Raw) > len(body) || string(body[n.Index:n.Index+len(n.Raw)]) != n.Raw {
					continue
				}
				desc := freeObjectHint
				if sp.jsonValue {
					desc = freeValueHint
				}
				if d := strings.TrimSpace(n.Get("description").String()); d != "" {
					desc = d + " (" + desc + ")"
				}
				d, _ := json.Marshal(desc)
				raw := `{"type":"string","description":` + string(d)
				if t := n.Get("title"); t.Type == gjson.String {
					raw += `,"title":` + t.Raw
				}
				cuts = append(cuts, cut{n.Index, n.Index + len(n.Raw), raw + "}"})
			}
		}
		return true
	})
	if len(cuts) == 0 {
		return body
	}
	sort.Slice(cuts, func(i, j int) bool { return cuts[i].from < cuts[j].from })
	out := make([]byte, 0, len(body)+len(cuts)*48)
	last := 0
	for _, c := range cuts {
		if c.from < last {
			continue
		}
		out = append(out, body[last:c.from]...)
		out = append(out, c.raw...)
		last = c.to
	}
	return append(out, body[last:]...)
}

// freeObjectPaths are the JSON-text parameters of each tool the client
// declared, by its name, for reading a Gemini model's calls back; nil
// when there are none.
func freeObjectPaths(tools []Tool) map[string][]freeArgPath {
	var out map[string][]freeArgPath
	for _, t := range tools {
		if len(t.Schema) == 0 {
			continue
		}
		for _, sp := range freeObjectSpots(gjson.ParseBytes(t.Schema)) {
			if out == nil {
				out = map[string][]freeArgPath{}
			}
			out[t.Name] = append(out[t.Name], freeArgPath{sp.path, sp.jsonValue})
		}
	}
	return out
}

// freeObjectPathsOf is freeObjectPaths for a request body as a client sent
// it, on any of the three APIs.
func freeObjectPathsOf(body []byte) map[string][]freeArgPath {
	tools := topGet(body, "tools")
	if !tools.IsArray() {
		return nil
	}
	var list []Tool
	tools.ForEach(func(_, tool gjson.Result) bool {
		name := tool.Get("function.name")
		if !name.Exists() {
			name = tool.Get("name")
		}
		for _, at := range []string{"function.parameters", "parameters", "input_schema"} {
			if root := tool.Get(at); root.IsObject() && name.String() != "" {
				list = append(list, Tool{Name: name.String(), Schema: json.RawMessage(root.Raw)})
			}
		}
		return true
	})
	return freeObjectPaths(list)
}

// geminiServed is whether a request for model on p goes to a Gemini
// model, by magpie's id for it or the name it is sent upstream under.
func geminiServed(modelIDs map[string]string, p provider.Provider, model string) bool {
	return geminiNamed(model) || geminiNamed(provider.UpstreamNameIn(modelIDs, p.ID, model))
}

// freeArgs reads JSON text at each tracked path back into the value the
// original schema accepts: an object schema's only a JSON object, an
// unconstrained one's any JSON value. Everything else stays byte for byte.
func freeArgs(args string, paths []freeArgPath) string {
	if len(paths) == 0 || !gjson.Valid(args) {
		return args
	}
	type rep struct {
		at, n int
		raw   string
	}
	var reps []rep
	var walk func(v gjson.Result, path []string, jsonValue bool)
	walk = func(v gjson.Result, path []string, jsonValue bool) {
		if len(path) == 0 {
			if v.Type != gjson.String {
				return
			}
			s := strings.TrimSpace(v.String())
			if (jsonValue || strings.HasPrefix(s, "{")) && gjson.Valid(s) {
				reps = append(reps, rep{v.Index, len(v.Raw), s})
			}
			return
		}
		seg := path[0]
		if seg == "[]" {
			if v.IsArray() {
				v.ForEach(func(_, e gjson.Result) bool {
					walk(e, path[1:], jsonValue)
					return true
				})
			}
			return
		}
		if v.IsObject() {
			v.ForEach(func(k, e gjson.Result) bool {
				if k.String() == seg {
					walk(e, path[1:], jsonValue)
				}
				return true
			})
		}
	}
	root := gjson.Parse(args)
	for _, p := range paths {
		walk(root, p.keys, p.jsonValue)
	}
	if len(reps) == 0 {
		return args
	}
	sort.Slice(reps, func(i, j int) bool { return reps[i].at < reps[j].at })
	var b strings.Builder
	last := 0
	for _, r := range reps {
		if r.at < last || r.at+r.n > len(args) {
			continue
		}
		b.WriteString(args[last:r.at])
		b.WriteString(r.raw)
		last = r.at + r.n
	}
	b.WriteString(args[last:])
	return b.String()
}

// freeEncoder hands its encoder a Gemini model's reply with each call's
// free objects read back: the arguments of a call to a tool that has any
// are held until the call is whole, and said at once.
type freeEncoder struct {
	streamEncoder
	paths []freeArgPath // of the call being held; nil when none is
	held  strings.Builder
	open  bool
	req   *Request
}

func (e *freeEncoder) event(ev Event) {
	if ev.Kind == KToolArgs && e.open {
		e.held.WriteString(ev.Text)
		return
	}
	e.release()
	if ev.Kind == KToolStart {
		if ps := e.req.Free[ev.Name]; len(ps) > 0 {
			e.paths, e.open = ps, true
		}
	}
	e.streamEncoder.event(ev)
}

func (e *freeEncoder) release() {
	if !e.open {
		return
	}
	e.open = false
	text := e.held.String()
	e.held.Reset()
	if text != "" {
		e.streamEncoder.event(Event{Kind: KToolArgs, Text: freeArgs(text, e.paths)})
	}
}

func (e *freeEncoder) finish() {
	e.release()
	e.streamEncoder.finish()
}

// freeResult is a Gemini model's whole reply with its calls' free objects
// read back.
func freeResult(res Result, tools map[string][]freeArgPath) Result {
	if len(tools) == 0 {
		return res
	}
	var parts []Part
	for i, p := range res.Parts {
		ps := tools[p.Name]
		if p.Kind != ToolCall || len(p.Args) == 0 || len(ps) == 0 {
			continue
		}
		if a := freeArgs(string(p.Args), ps); a != string(p.Args) {
			if parts == nil {
				parts = append([]Part(nil), res.Parts...)
			}
			parts[i].Args = json.RawMessage(a)
		}
	}
	if parts != nil {
		res.Parts = parts
	}
	return res
}

// freeTidy reads back, in a Gemini model's reply relayed as it came, the
// free objects of its calls: Chat's tool_calls, Responses' function_call
// items and argument deltas, and Messages' tool_use input. A streamed
// call to a tool with free objects is told with its argument pieces
// emptied until its whole arguments can be read back. Chat sends them
// in the piece that closes the JSON value. Responses and Messages hold
// the last delta until the event that ends the call. Every other event
// passes as it came; a reply that isn't a stream is held whole.
type freeTidy struct {
	proto provider.Protocol
	tools map[string][]freeArgPath
	buf   stageBuf

	calls map[string]*freeCall
	order []string // incomplete Chat calls in opening order
}

type freeCall struct {
	key, id string // Responses can address one call by output index or item ID
	paths   []freeArgPath
	text    strings.Builder
	whole   jsonWhole
	pending *freeHeld
}

// freeHeld is a delta event held back, its data decoded.
type freeHeld struct {
	ev   map[string]any
	pre  []byte // the lines before its data
	post []byte // its data line's end, and the lines after it
}

func (t *freeTidy) write(b []byte) []byte {
	return t.buf.writeEvents(b, t.event)
}

func (t *freeTidy) flush() []byte {
	b := t.buf.take()
	var out []byte
	if len(b) > 0 {
		out = t.event(b)
	}
	return append(out, t.drain()...)
}

// drain is what is still held at the end of a stream: Chat's calls in a
// chunk of their own, the last deltas with what they held so far.
func (t *freeTidy) drain() []byte {
	var out []byte
	if t.proto == provider.Chat {
		if len(t.order) == 0 {
			return nil
		}
		choices := t.chatHeld("")
		if len(choices) == 0 {
			return nil
		}
		chunk := map[string]any{"object": "chat.completion.chunk", "choices": choices}
		if nb, err := marshalPlain(chunk); err == nil {
			out = append(append(append(out, "data: "...), nb...), "\n\n"...)
		}
		return out
	}
	var keys []string
	for k, c := range t.calls {
		if c.pending != nil && k == c.key {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		c := t.calls[k]
		out = append(out, c.emit(nil, c.arguments())...)
	}
	t.calls = nil
	return out
}

// freeDataOf is a stream event's data line: where it starts and ends in b,
// and what it holds.
func freeDataOf(b []byte) (from, to int, data []byte, ok bool) {
	at := 0
	for at < len(b) {
		end := bytes.IndexByte(b[at:], '\n')
		if end < 0 {
			end = len(b)
		} else {
			end += at + 1
		}
		line := bytes.TrimRight(b[at:end], "\r\n")
		if d, found := bytes.CutPrefix(line, []byte("data:")); found {
			return at, at + len(line), bytes.TrimSpace(d), true
		}
		at = end
	}
	return 0, 0, nil, false
}

// event is one stream event, as it goes on: as it came, rewritten, held
// (nothing), or with what was held before it.
func (t *freeTidy) event(b []byte) []byte {
	from, to, data, ok := freeDataOf(b)
	if !ok || len(data) == 0 || data[0] != '{' {
		if ok && string(data) == "[DONE]" && t.proto == provider.Chat && len(t.order) > 0 {
			return append(t.drain(), b...)
		}
		return b
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var ev map[string]any
	if dec.Decode(&ev) != nil || ev == nil {
		return b
	}
	h := &freeHeld{ev: ev, pre: append([]byte(nil), b[:from]...), post: append([]byte(nil), b[to:]...)}
	switch t.proto {
	case provider.Chat:
		if !t.chat(ev) {
			return b
		}
		return h.bytes()
	case provider.Responses:
		return t.responses(h, b)
	case provider.Anthropic:
		return t.anthropic(h, b)
	}
	return b
}

func (h *freeHeld) bytes() []byte {
	nb, err := marshalPlain(h.ev)
	if err != nil {
		return nil
	}
	out := append([]byte(nil), h.pre...)
	out = append(append(out, "data: "...), nb...)
	return append(out, h.post...)
}

func (t *freeTidy) hold(key, name string) *freeCall {
	if c := t.calls[key]; c != nil {
		return c
	}
	paths := t.tools[name]
	if len(paths) == 0 {
		return nil
	}
	if t.calls == nil {
		t.calls = make(map[string]*freeCall)
	}
	c := &freeCall{key: key, paths: paths}
	t.calls[key] = c
	if t.proto == provider.Chat {
		t.order = append(t.order, key)
	}
	return c
}

func (c *freeCall) arguments() string { return freeArgs(c.text.String(), c.paths) }

// Chat has no end event for one tool call. An unfinished value still
// belongs to its own choice if the stream stops short.
func (t *freeTidy) chatHeld(ci string) []any {
	byChoice := map[string][]any{}
	var choices []string
	keep := t.order[:0]
	for _, key := range t.order {
		c, idx, _ := strings.Cut(key, "/")
		if ci != "" && c != ci {
			keep = append(keep, key)
			continue
		}
		call := t.calls[key]
		delete(t.calls, key)
		if call.text.Len() == 0 {
			continue
		}
		if _, seen := byChoice[c]; !seen {
			choices = append(choices, c)
		}
		byChoice[c] = append(byChoice[c], map[string]any{"index": json.Number(idx), "function": map[string]any{"arguments": call.arguments()}})
	}
	t.order = keep
	if ci != "" {
		return byChoice[ci]
	}
	var out []any
	for _, c := range choices {
		n, _ := strconv.Atoi(c)
		out = append(out, map[string]any{"index": n, "delta": map[string]any{"tool_calls": byChoice[c]}})
	}
	return out
}

func (t *freeTidy) chatArgs(call *freeCall, piece string) string {
	if !call.whole.feed(piece) {
		call.text.WriteString(piece)
		return ""
	}
	delete(t.calls, call.key)
	for i, k := range t.order {
		if k == call.key {
			t.order = append(t.order[:i], t.order[i+1:]...)
			break
		}
	}
	if call.text.Len() == 0 {
		return freeArgs(piece, call.paths)
	}
	call.text.WriteString(piece)
	return call.arguments()
}

func (t *freeTidy) chat(ev map[string]any) bool {
	changed := false
	choices, _ := ev["choices"].([]any)
	for _, c := range choices {
		cm, _ := c.(map[string]any)
		if cm == nil {
			continue
		}
		ci := jsonText(cm["index"])
		d, _ := cm["delta"].(map[string]any)
		if d != nil {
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
				name, _ := fn["name"].(string)
				call := t.hold(ci+"/"+idx, name)
				if piece, ok := fn["arguments"].(string); call != nil && ok && piece != "" {
					fn["arguments"] = t.chatArgs(call, piece)
					changed = true
				}
			}
		}
		if fr, _ := cm["finish_reason"].(string); fr != "" && len(t.order) > 0 {
			held := t.chatHeld(ci)
			if len(held) > 0 {
				if d == nil {
					d = map[string]any{}
					cm["delta"] = d
				}
				calls, _ := d["tool_calls"].([]any)
				d["tool_calls"] = append(calls, held...)
				changed = true
			}
		}
		// a whole reply's message
		if m, _ := cm["message"].(map[string]any); m != nil {
			calls, _ := m["tool_calls"].([]any)
			for _, tc := range calls {
				tm, _ := tc.(map[string]any)
				fn, _ := tm["function"].(map[string]any)
				name, _ := fn["name"].(string)
				if ps := t.tools[name]; fn != nil && len(ps) > 0 && set(fn, "arguments", func(s string) string { return freeArgs(s, ps) }) {
					changed = true
				}
			}
		}
	}
	return changed
}

// emit releases the previous delta, keeping the last one for the full value.
func (c *freeCall) emit(next *freeHeld, args string) []byte {
	h := c.pending
	c.pending = next
	if h == nil {
		return nil
	}
	if d, ok := h.ev["delta"].(map[string]any); ok {
		d["partial_json"] = args
	} else {
		h.ev["delta"] = args
	}
	return h.bytes()
}

func (t *freeTidy) responses(h *freeHeld, b []byte) []byte {
	ev := h.ev
	changed := false
	item := func(it map[string]any) {
		if it == nil || it["type"] != "function_call" {
			return
		}
		name, _ := it["name"].(string)
		if ps := t.tools[name]; len(ps) > 0 && set(it, "arguments", func(s string) string { return freeArgs(s, ps) }) {
			changed = true
		}
	}
	var pre []byte
	switch ev["type"] {
	case "response.output_item.added":
		if it, _ := ev["item"].(map[string]any); it != nil && it["type"] == "function_call" {
			name, _ := it["name"].(string)
			id, _ := it["id"].(string)
			if i := ev["output_index"]; i != nil {
				if c := t.hold("#"+jsonText(i), name); c != nil && id != "" {
					c.id = id
					t.calls[id] = c
				}
			} else if id != "" {
				t.hold(id, name)
			}
		}
	case "response.function_call_arguments.delta", "response.function_call_arguments.done":
		id, _ := ev["item_id"].(string)
		c := t.calls[id]
		if c == nil {
			c = t.calls["#"+jsonText(ev["output_index"])]
		}
		if c == nil {
			break
		}
		if ev["type"] == "response.function_call_arguments.delta" {
			s, _ := ev["delta"].(string)
			c.text.WriteString(s)
			return c.emit(h, "")
		}
		args, ok := ev["arguments"].(string)
		if !ok {
			args = c.text.String()
		}
		args = freeArgs(args, c.paths)
		pre = c.emit(nil, args)
		ev["arguments"] = args
		delete(t.calls, c.key)
		delete(t.calls, c.id)
		changed = true
	}
	it, _ := ev["item"].(map[string]any)
	item(it)
	res, _ := ev["response"].(map[string]any)
	if res == nil && ev["object"] == "response" {
		res = ev
	}
	if res != nil {
		out, _ := res["output"].([]any)
		for _, o := range out {
			im, _ := o.(map[string]any)
			item(im)
		}
	}
	if changed {
		b = h.bytes()
	}
	if len(pre) == 0 {
		return b
	}
	return append(pre, b...)
}

func (t *freeTidy) anthropic(h *freeHeld, b []byte) []byte {
	ev := h.ev
	changed := false
	block := func(bl map[string]any) {
		if bl == nil || bl["type"] != "tool_use" || bl["input"] == nil {
			return
		}
		name, _ := bl["name"].(string)
		ps := t.tools[name]
		if len(ps) == 0 {
			return
		}
		in, err := marshalPlain(bl["input"])
		if err != nil {
			return
		}
		if out := freeArgs(string(in), ps); out != string(in) {
			bl["input"] = json.RawMessage(out)
			changed = true
		}
	}
	content, _ := ev["content"].([]any)
	for _, c := range content {
		cm, _ := c.(map[string]any)
		block(cm)
	}
	key := jsonText(ev["index"])
	var pre []byte
	switch ev["type"] {
	case "content_block_start":
		cb, _ := ev["content_block"].(map[string]any)
		block(cb)
		if cb != nil && cb["type"] == "tool_use" {
			name, _ := cb["name"].(string)
			t.hold(key, name)
		}
	case "content_block_delta":
		d, _ := ev["delta"].(map[string]any)
		if c := t.calls[key]; c != nil && d["type"] == "input_json_delta" {
			s, _ := d["partial_json"].(string)
			c.text.WriteString(s)
			return c.emit(h, "")
		}
	case "content_block_stop":
		if c := t.calls[key]; c != nil {
			pre = c.emit(nil, c.arguments())
			delete(t.calls, key)
		}
	}
	if changed {
		b = h.bytes()
	}
	if len(pre) == 0 {
		return b
	}
	return append(pre, b...)
}

// whole is a reply that came whole with its calls' free objects read
// back.
func (t *freeTidy) whole(b []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var ev map[string]any
	if dec.Decode(&ev) != nil || ev == nil {
		return b
	}
	h := &freeHeld{ev: ev}
	var out []byte
	switch t.proto {
	case provider.Chat:
		if !t.chat(ev) {
			return b
		}
		out, _ = marshalPlain(ev)
	case provider.Responses:
		out = t.responses(h, nil)
	case provider.Anthropic:
		out = t.anthropic(h, nil)
	}
	if len(out) == 0 {
		return b
	}
	if t.proto != provider.Chat {
		// h.bytes() said it as an event's data line
		out = bytes.TrimPrefix(out, []byte("data: "))
	}
	return out
}
