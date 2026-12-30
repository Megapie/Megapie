package gateway

import (
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// Kimi rejects untyped enum and const values (#886) and untyped
// reference targets, but also rejects a type beside a reference
// (#3205). Plan both kinds of insertions before copying the body.
func kimiToolTypes(p provider.Provider, to provider.Protocol, body []byte) []byte {
	if !isKimi(p, to) {
		return body
	}
	refs := bodyHas(body, `"$ref"`)
	values := bodyHas(body, `"enum"`) || bodyHas(body, `"const"`)
	if !refs && !values {
		return body
	}
	var edits []rawEdit
	eachToolSchema(body, func(root gjson.Result) {
		infer := schemaInference{root: root}
		visited := make(map[string]bool)
		targets := make(map[int]gjson.Result)
		walkSchema(root, func(node gjson.Result) {
			if refs {
				if ref := node.Get("$ref"); ref.Type == gjson.String {
					t := kimiRefTarget(root, ref, visited)
					if t.IsObject() && untypedForKimi(t) {
						targets[t.Index] = t
					}
					return
				}
			}
			if !values || node.Get("type").Exists() {
				return
			}
			typ, _ := kimiEnumType(node)
			if typ == "" {
				return
			}
			if k := keywordType(node); k == "object" || k == "array" {
				typ = `"` + k + `"`
			}
			if refs {
				if infer.assigned == nil {
					infer.assigned = make(map[int]string)
				}
				infer.assigned[node.Index] = typ
			}
			edits = addSchemaMember(edits, body, node, `"type":`, typ)
		})
		// A union refers to the types its children will have on the
		// wire, even when their definitions follow the reference.
		for at, node := range targets {
			if infer.assigned[at] != "" {
				continue
			}
			if typ := kimiSchemaType(&infer, node); typ != "" {
				edits = addSchemaMember(edits, body, node, `"type":`, typ)
			}
		}
	})
	return spliceValues(body, edits)
}

// isKimi is whether p is served by Moonshot: the Kimi platform's API or a
// Kimi Code membership's.
func isKimi(p provider.Provider, to provider.Protocol) bool {
	switch provider.HostOf(p.Base(to)) {
	case "api.moonshot.ai", "api.moonshot.cn", "api.kimi.com", "api.kimi.ai":
		return true
	}
	return strings.HasPrefix(p.VendorPreset(), "moonshot") || strings.HasPrefix(p.VendorPreset(), "kimi")
}

// Kimi accepts one scalar type and, if present, null beside an enum.
// The second result distinguishes a mixed enum from an absent one.
func kimiEnumType(node gjson.Result) (string, bool) {
	var t string
	var null bool
	if e := node.Get("enum"); e.IsArray() {
		t, null = enumType(e)
	} else if c := node.Get("const"); c.Exists() {
		t = scalarType(c)
	} else {
		return "", false
	}
	if t == "" {
		return "", true
	}
	if null {
		return `["` + t + `","null"]`, true
	}
	return `"` + t + `"`, true
}

// kimiLockedSampling is body without temperature and top_p when the model's
// server locks them to one value: since kimi-k2.5 every kimi-kX.Y on both
// Kimi platforms (Moonshot's API and a Kimi Code membership's), Kimi
// Code's own kimi-for-coding and k3*, and the same models on Volcengine
// Ark, whose coding plan serves kimi-kX.Y behind hosts the preset's plans
// and a provider added by hand both reach (#4495: 400 "Volcengine Ark:
// `temperature` only 1 is allowed for this model"). A client that sends
// its own defaults — VS Code Copilot's chat sends temperature 0.1 and
// top_p 1 — is refused 400 "invalid temperature: only 1 is allowed for
// this model" before any token is read (a K2.5/K2.6 with thinking off
// takes only 0.6), and the whole request fails. Left out, the server
// fills in the value the model and mode want, so no number is written
// here. Models that take a range — moonshot-v1-*, kimi-k2-0905-preview,
// kimi-k2-thinking, kimi-latest — keep what the user set, as does anyone
// not served by Moonshot or Ark.
//
// Kimi's servers fix presence_penalty and frequency_penalty (at 0) on the
// same models, its docs asking for both to be omitted, so they go without
// those too; Ark's docs don't say, and a refusal there is read as it comes
// (refusedSampling).
//
// Kimi Work's plugin (kimi-work) serves Work's models at Kimi's own
// agent-gw, which locks them the same way: Work's menu names them k3-agent,
// k3d1-agent (K3.1 Pro) and k2d8-preview (K2.8), and an agent's own
// temperature failed every request ("kimi work 插件要求temperature 必须为1",
// ousfifty on X). The plugin's address is plugin://kimi-work, so the host
// checks above can't see it: the plugin's id says it.
func kimiLockedSampling(p provider.Provider, to provider.Protocol, model string, body []byte) []byte {
	kimi := isKimi(p, to) || p.PluginProvider() == "kimi-work"
	if !kimi && !isArk(p) {
		return body
	}
	if !kimiLockedSamplingModel(model) {
		return body
	}
	if kimi {
		return withoutFields(body, "temperature", "top_p", "presence_penalty", "frequency_penalty")
	}
	return withoutFields(body, "temperature", "top_p")
}

// kimiLockedSamplingModel is whether the model's server locks temperature
// and top_p: kimi-for-coding* and k3* on Kimi Code, and kimi-k2.5 and
// later (kimi-k2.6, kimi-k3, …) on either platform. Kimi Work writes the
// version's dot as a d (k2d8-preview is K2.8, k3d1-agent K3.1). A leading
// "vendor/" is ignored.
func kimiLockedSamplingModel(model string) bool {
	m := strings.ToLower(model)
	if i := strings.LastIndexByte(m, '/'); i >= 0 {
		m = m[i+1:]
	}
	if strings.HasPrefix(m, "kimi-for-coding") {
		return true
	}
	v, ok := strings.CutPrefix(m, "kimi-k")
	if !ok {
		if v, ok = strings.CutPrefix(m, "k"); !ok {
			return false
		}
	}
	major, rest := leadingInt(v)
	if major < 0 {
		return false
	}
	if major != 2 {
		return major >= 3
	}
	if !strings.HasPrefix(rest, ".") && !strings.HasPrefix(rest, "d") {
		return false // kimi-k2-thinking, kimi-k2-0905-preview
	}
	minor, _ := leadingInt(rest[1:])
	return minor >= 5
}

// leadingInt reads the decimal integer s begins with, -1 when there is
// none, and what follows it.
func leadingInt(s string) (int, string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return -1, s
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return -1, s
	}
	return n, s[i:]
}

// Codex's zod schemas chain local references, sometimes with a
// format or a description on the way (#3205). A repeated name in
// one tool means a cycle or an already processed chain.
func kimiRefTarget(root, ref gjson.Result, visited map[string]bool) gjson.Result {
	var node gjson.Result
	for ref.Type == gjson.String {
		if visited[ref.Str] {
			return gjson.Result{}
		}
		visited[ref.Str] = true
		node = refTarget(root, ref.Str)
		ref = node.Get("$ref")
	}
	return node
}

// untypedForKimi is whether Kimi refuses s as a $ref's target: it has no
// type, isn't {}, an anyOf, or a $ref with nothing but notes beside it.
func untypedForKimi(s gjson.Result) bool {
	if s.Get("type").Exists() || s.Get("anyOf").Exists() {
		return false
	}
	only := true
	n := 0
	s.ForEach(func(k, _ gjson.Result) bool {
		n++
		switch k.String() {
		case "$ref", "description", "title", "default", "examples", "$comment":
		default:
			only = false
		}
		return true
	})
	if n == 0 {
		return false
	}
	return !(only && s.Get("$ref").Exists())
}

// allKimiTypes is every JSON Schema type, which Kimi takes for a schema
// that may be anything.
const allKimiTypes = `["string","number","integer","boolean","object","array","null"]`

// kimiSchemaType is the type, as JSON, an untyped schema s is given: the
// one (or the ones) its keywords and branches say, every type when they
// say nothing, and "" for an enum no type Kimi takes beside one can hold.
func kimiSchemaType(infer *schemaInference, s gjson.Result) string {
	if t := keywordType(s); t == "object" || t == "array" {
		// properties or items say it before its values do: a schema
		// with items and a string enum given "string" went on with
		// items beside a string, as a Gemini one did before
		// geminiSchemaType read its keywords first (#3867)
		return `"` + t + `"`
	}
	if t, ok := kimiEnumType(s); ok {
		return t
	}
	ts := infer.types(s)
	if len(ts) == 0 {
		return allKimiTypes
	}
	var names []string
	for _, t := range []string{"string", "number", "integer", "boolean", "object", "array", "null"} {
		if ts[t] && !(t == "integer" && ts["number"]) {
			names = append(names, `"`+t+`"`)
		}
	}
	if len(names) == 1 {
		return names[0]
	}
	return "[" + strings.Join(names, ",") + "]"
}
