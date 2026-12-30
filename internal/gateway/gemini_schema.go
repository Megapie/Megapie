package gateway

import (
	"strings"

	"github.com/tidwall/gjson"
)

// geminiToolTypes is body with a type written into each schema of its
// tools' that has none, for a Gemini model whoever serves it. Vertex AI
// takes a function declaration's parameters as its own Schema object, whose
// type is required, and turns the whole request away over one schema
// without it, though the tool is never called: 400 "Unable to submit
// request because `mcp__cua-driver__drag` functionDeclaration
// `parameters.target` schema didn't specify the schema type field."
// (kthink on Discord: dsh with cua-driver's MCP tools, Command Code's
// google/gemini-3.8-flash, which its gateway serves on Vertex). Whoever
// relays a Chat, Responses or Messages body to Vertex — a plugin's
// gateway, a router, a relay — turns the schema into Vertex's, and an
// untyped node stays untyped, so it is keyed on the model, not the
// provider.
//
// Each schema with no type is given the one its values (enum, const,
// default), keywords (properties: object, items: array, pattern:
// string …; an object's or array's before its values) or branches (anyOf, oneOf, allOf, a local $ref) say, null
// left out: Vertex has one type a node, nullable apart. A node whose
// branches have more than one type, or a $ref or union whose types can't
// be told, is left as it came: no one type is right for it. One that says
// nothing ({} or only a description) goes as a string of JSON text
// (geminiToolJSON); a tool's root is an object. "not" and "if" are left
// alone: a type there would turn the rule round. The type is written in place,
// after the schema's brace, so the rest of the body and a cache's prefix
// stay as they were; every other model's body goes as it came.
//
// Boolean schemas and x- keywords, which a Schema object can't hold
// either, are taken out first (shapeSchema).
//
// Google's own Gemini API and Code Assist are sent parametersJsonSchema,
// which takes JSON Schema whole, so a Gemini-shaped body isn't walked.
func geminiToolTypes(body []byte) []byte {
	model := topGet(body, "model").String()
	return geminiTypes(model, geminiToolJSON(model, body), false)
}

// geminiToolJSON is body with the client's own free objects and
// unconstrained parameters as JSON text (gemini_free_objects.go), for a
// Gemini model. forwardOnce runs it before a vendor's schema fitting
// (copilotGeminiToolShapes) adds or flattens nodes, so each one it
// rewrites is one the client's tools name, and its reply is read back.
func geminiToolJSON(model string, body []byte) []byte {
	if !geminiNamed(model) {
		return body
	}
	return geminiFreeObjects(body)
}

// geminiTypes is geminiToolTypes, with keepUnions leaving a union node
// (anyOf or oneOf) without the type written beside it: Copilot's Gemini
// turns the request away over `type: string` next to a nullable
// `anyOf: [string, null]` (#4374, isolated by one field in a live request),
// whatever the union's branches say, so a union goes as its client wrote it.
// Its branches are typed as ever.
func geminiTypes(model string, body []byte, keepUnions bool) []byte {
	if !geminiNamed(model) {
		return body
	}
	var edits []rawEdit
	eachToolSchema(body, func(root gjson.Result) {
		if !at(body, root) {
			return
		}
		old := body[root.Index : root.Index+len(root.Raw)]
		fixed := geminiParameterTypes(old, keepUnions)
		if !sameSlice(old, fixed) {
			edits = replaceValue(edits, body, old, bytesStr(fixed))
		}
	})
	return spliceValues(body, edits)
}

// Resolve references after normalizing the types they name. Only the
// parameter schema is rewritten between passes, never the conversation.
func geminiParameterTypes(schema []byte, keepUnions bool) []byte {
	root := gjson.Parse(bytesStr(schema))
	if text, ok := shapeSchema(root); ok && text != root.Raw {
		schema = []byte(text)
		root = gjson.Parse(text)
	}
	if fixed := geminiTypeLists(schema, root); !sameSlice(fixed, schema) {
		schema = fixed
		root = gjson.Parse(bytesStr(schema))
	}
	var edits []rawEdit
	infer := schemaInference{root: root}
	w := schemaWalk{
		keyword: func(_, key, _ gjson.Result) bool { return key.Str != "if" && key.Str != "not" },
		object: func(node gjson.Result) {
			isRoot := node.Index == root.Index
			if node.Get("type").Exists() || keepUnions && !isRoot && (node.Get("anyOf").Exists() || node.Get("oneOf").Exists()) {
				return
			}
			if t := geminiSchemaType(&infer, node, isRoot); t != "" {
				edits = addSchemaMember(edits, schema, node, `"type":`, bytesStr(appendJSONString(nil, t)))
			}
		},
	}
	w.walk(root)
	return editedBody(schema, edits)
}

// geminiNamed is whether a model id names a Gemini model: gemini-…, a
// relay's or router's vendor/gemini-… (google/gemini-3.8-flash,
// vertex_ai/gemini-…), or one in a dotted namespace: Databricks AI
// Gateway serves system.ai.gemini-4-neon (#9460).
func geminiNamed(id string) bool {
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	id = strings.ToLower(id)
	return strings.HasPrefix(id, "gemini") || strings.Contains(id, ".gemini-")
}

// geminiSchemaType is the one type an untyped schema s is given for
// Vertex, "" when it is left as it came.
func geminiSchemaType(infer *schemaInference, s gjson.Result, isRoot bool) string {
	if t := keywordType(s); t == "object" || t == "array" {
		// properties or items say it before its values do: a schema
		// with items and a string enum given "string" went to Google
		// with items on a string, and Antigravity turned the whole turn
		// away ("properties[display].items: field predicate failed:
		// $type == Type.ARRAY", ferock on Discord)
		return t
	}
	if c := s.Get("const"); c.Exists() {
		return scalarType(c)
	}
	if e := s.Get("enum"); e.IsArray() {
		t, _ := enumType(e)
		return t
	}
	ts := infer.types(s)
	single := ""
	for typ := range ts {
		if typ == "null" || typ == "integer" && ts["number"] {
			continue
		}
		if single != "" {
			return ""
		}
		single = typ
	}
	if single != "" {
		return single
	}
	if isRoot {
		return "object"
	}
	for _, k := range []string{"$ref", "anyOf", "oneOf", "allOf"} {
		if s.Get(k).Exists() {
			return ""
		}
	}
	if d := s.Get("default"); d.Exists() && d.Type != gjson.Null {
		switch {
		case d.IsObject():
			return "object"
		case d.IsArray():
			return "array"
		}
		if t := scalarType(d); t != "" {
			return t
		}
	}
	return "string"
}

func schemaNeedsShape(node gjson.Result) bool {
	if node.Type == gjson.True || node.Type == gjson.False {
		return true
	}
	if !node.IsObject() {
		return false
	}
	need := false
	node.ForEach(func(key, v gjson.Result) bool {
		if strings.HasPrefix(key.Str, "x-") {
			need = true
			return false
		}
		switch schemaChildrenOf(key.Str) {
		case schemaMap, schemaList:
			v.ForEach(func(_, child gjson.Result) bool {
				need = schemaNeedsShape(child)
				return !need
			})
		case schemaSingle:
			need = schemaNeedsShape(v)
		case schemaLimit:
			need = v.IsObject() && schemaNeedsShape(v)
		}
		return !need
	})
	return need
}

// shapeSchema prepares one tool schema for a Gemini model. Two forms
// of JSON Schema have no place in a Vertex Schema object, and Google
// turns the whole request away over either:
//
//   - a boolean schema (items: true, a property's true or false): "Invalid
//     value at '…items.items' (…aiplatform.master.Schema), true" (han_tiv
//     on Discord, an MCP tool's array of arrays of anything). True is {},
//     any value, and is typed below like any other {}; false, no value, is
//     left out: a property of it, a branch of it, a keyword of it.
//     additionalProperties and the unevaluated ones keep theirs, which a
//     relay already knows to drop.
//   - an x- keyword, a vendor's own annotation, which no model reads: MCP's
//     x-mcp-header (the 2026-07-28 spec, SEP-2243) on a property, which a
//     relay to Vertex answered 'Unknown name "x-mcp-header" at …
//     properties[2].value: Cannot find field'. Only a schema's own keys
//     are keywords: a property named x-… stays.
//
// A schema with neither goes byte for byte as it came; one with either is
// written again in its own order.
func shapeSchema(s gjson.Result) (raw string, keep bool) {
	switch s.Type {
	case gjson.True:
		return "{}", true
	case gjson.False:
		return "", false
	}
	if !s.IsObject() || !schemaNeedsShape(s) {
		return s.Raw, true
	}
	var b strings.Builder
	b.WriteByte('{')
	first := true
	put := func(key, val string) {
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.WriteString(key)
		b.WriteByte(':')
		b.WriteString(val)
	}
	s.ForEach(func(key, v gjson.Result) bool {
		k := key.String()
		kind := schemaChildrenOf(k)
		switch {
		case strings.HasPrefix(k, "x-"):
		case kind == schemaMap && v.IsObject():
			var m strings.Builder
			m.WriteByte('{')
			n := 0
			v.ForEach(func(name, sub gjson.Result) bool {
				if r, ok := shapeSchema(sub); ok {
					if n > 0 {
						m.WriteByte(',')
					}
					n++
					m.WriteString(name.Raw)
					m.WriteByte(':')
					m.WriteString(r)
				}
				return true
			})
			m.WriteByte('}')
			put(key.Raw, m.String())
		case kind == schemaSingle, kind == schemaLimit && v.IsObject():
			if r, ok := shapeSchema(v); ok {
				put(key.Raw, r)
			}
		case kind == schemaList && v.IsArray():
			var m strings.Builder
			m.WriteByte('[')
			n := 0
			v.ForEach(func(_, sub gjson.Result) bool {
				if r, ok := shapeSchema(sub); ok {
					if n > 0 {
						m.WriteByte(',')
					}
					n++
					m.WriteString(r)
				}
				return true
			})
			m.WriteByte(']')
			put(key.Raw, m.String())
		default:
			put(key.Raw, v.Raw)
		}
		return true
	})
	b.WriteByte('}')
	return b.String(), true
}
