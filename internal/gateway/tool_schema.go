package gateway

import "github.com/tidwall/gjson"

// Each root has its own local references. Its offsets refer to body,
// including the spaces before the top-level object.
func eachToolSchema(body []byte, f func(gjson.Result)) {
	raw, members, ok := topMembers(body)
	if !ok {
		return
	}
	for _, m := range members {
		if !keyIs(raw[m.k0:m.k1], "tools") {
			continue
		}
		tools := gjson.Parse(bytesStr(raw[m.v0:m.v1]))
		if !tools.IsArray() {
			return
		}
		tools.Index = skipJSONSpace(body, 0) + m.v0
		tools.ForEach(func(_, tool gjson.Result) bool {
			toolSchemasIn(tool, f)
			return true
		})
		return
	}
}

func toolSchemasIn(tool gjson.Result, f func(gjson.Result)) {
	if !tool.IsObject() {
		return
	}
	tool.ForEach(func(key, v gjson.Result) bool {
		switch key.Str {
		case "function":
			toolSchemasIn(v, f)
		case "parameters", "input_schema":
			if v.IsObject() {
				f(v)
			}
		}
		return true
	})
}

// Only these keywords contain schemas. Property names, defaults,
// enum values and examples can themselves look like keywords.
type schemaChildren uint8

const (
	schemaData schemaChildren = iota
	schemaMap
	schemaSingle
	schemaList
	schemaLimit // false here means "nothing else" and survives conversion to Gemini
)

func schemaChildrenOf(key string) schemaChildren {
	switch key {
	case "properties", "patternProperties", "$defs", "definitions", "dependentSchemas":
		return schemaMap
	case "items", "contains", "propertyNames", "not", "if", "then", "else", "contentSchema":
		return schemaSingle
	case "anyOf", "oneOf", "allOf", "prefixItems":
		return schemaList
	case "additionalProperties", "additionalItems", "unevaluatedItems", "unevaluatedProperties":
		return schemaLimit
	}
	return schemaData
}

type schemaWalk struct {
	object  func(gjson.Result)
	keyword func(node, key, value gjson.Result) bool // false skips this child
}

func walkSchema(node gjson.Result, visit func(gjson.Result)) {
	schemaWalk{object: visit}.walk(node)
}

func (w schemaWalk) walk(node gjson.Result) {
	switch {
	case node.IsArray():
		node.ForEach(func(_, child gjson.Result) bool {
			w.walk(child)
			return true
		})
	case node.IsObject():
		if w.object != nil {
			w.object(node)
		}
		node.ForEach(func(key, v gjson.Result) bool {
			if w.keyword != nil && !w.keyword(node, key, v) {
				return true
			}
			switch schemaChildrenOf(key.Str) {
			case schemaMap:
				if v.IsObject() {
					v.ForEach(func(_, child gjson.Result) bool {
						w.walk(child)
						return true
					})
				}
			case schemaSingle, schemaList, schemaLimit:
				w.walk(v)
			}
			return true
		})
	}
}

func addSchemaMember(edits []rawEdit, body []byte, node gjson.Result, prefix, value string) []rawEdit {
	start := node.Index
	if start < 0 || start+len(node.Raw) > len(body) || !node.IsObject() || string(body[start:start+len(node.Raw)]) != node.Raw {
		return edits
	}
	sep := ","
	if firstByte(body[start+1:]) == '}' {
		sep = ""
	}
	return append(edits, rawEdit{at: start + 1, end: start + 1, with: prefix + value + sep})
}
