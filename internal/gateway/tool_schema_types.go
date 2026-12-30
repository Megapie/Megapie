package gateway

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

// Decode the URI fragment before the JSON Pointer escapes (RFC 6901,
// sections 4 and 6). A name such as file%7E1name denotes file/name.
func refToken(token string) string {
	if decoded, err := url.PathUnescape(token); err == nil {
		token = decoded
	}
	return strings.ReplaceAll(strings.ReplaceAll(token, "~1", "/"), "~0", "~")
}

func refIndex(token string) (int, bool) {
	n, err := strconv.Atoi(token)
	return n, err == nil && n >= 0 && strconv.Itoa(n) == token
}

func decodedRef(root map[string]any, ref string) (any, bool) {
	if ref == "#" {
		return root, true
	}
	if rest, ok := strings.CutPrefix(ref, "#/"); ok {
		var cur any = root
		for part := range strings.SplitSeq(rest, "/") {
			token := refToken(part)
			switch node := cur.(type) {
			case map[string]any:
				cur = node[token]
			case []any:
				i, valid := refIndex(token)
				if !valid || i >= len(node) {
					return nil, false
				}
				cur = node[i]
			default:
				return nil, false
			}
			if cur == nil {
				break
			}
		}
		if cur != nil {
			return cur, true
		}
	}
	return nil, false
}

// refTarget keeps the original byte offsets for editing the target.
func refTarget(root gjson.Result, ref string) gjson.Result {
	if ref == "#" {
		return root
	}
	rest, ok := strings.CutPrefix(ref, "#/")
	if !ok {
		return gjson.Result{}
	}
	cur := root
	for part := range strings.SplitSeq(rest, "/") {
		token := refToken(part)
		switch {
		case cur.IsObject():
			cur = cur.Get(gjson.Escape(token))
		case cur.IsArray():
			if _, valid := refIndex(token); !valid {
				return gjson.Result{}
			}
			cur = cur.Get(token)
		default:
			return gjson.Result{}
		}
	}
	return cur
}

// Reference names are local to one tool. Completed type sets are read-only.
type schemaInference struct {
	root     gjson.Result
	assigned map[int]string // types already chosen for other nodes, by byte offset
	refs     map[string]map[string]bool
	loops    map[string]bool
	finished []string
}

func (r *schemaInference) referenceTypes(ref string) map[string]bool {
	if ts, ok := r.refs[ref]; ok {
		if ts == nil {
			if r.loops == nil {
				r.loops = make(map[string]bool)
			}
			r.loops[ref] = true
		}
		return ts
	}
	if r.refs == nil {
		r.refs = make(map[string]map[string]bool)
	}
	start := len(r.finished)
	r.refs[ref] = nil // being resolved
	ts := r.types(refTarget(r.root, ref))
	if r.loops[ref] {
		// Descendants may have seen this definition before its type
		// was known. Only reuse those answers inside the same cycle.
		for _, child := range r.finished[start:] {
			delete(r.refs, child)
		}
		r.finished = r.finished[:start]
		delete(r.loops, ref)
	}
	if len(r.loops) != 0 {
		r.finished = append(r.finished, ref)
	}
	if ts == nil {
		ts = map[string]bool{}
	}
	r.refs[ref] = ts
	return ts
}

func (r *schemaInference) types(s gjson.Result) map[string]bool {
	if !s.IsObject() {
		return nil
	}
	declared := s.Get("type")
	if typ := r.assigned[s.Index]; typ != "" {
		declared = gjson.Parse(typ)
	}
	if declared.Exists() {
		ts := map[string]bool{}
		for _, v := range declared.Array() {
			ts[v.String()] = true
		}
		return ts
	}
	if ref := s.Get("$ref"); ref.Type == gjson.String {
		return r.referenceTypes(ref.Str)
	}
	ts := map[string]bool{}
	if c := s.Get("const"); c.Exists() {
		ts[schemaValueType(c)] = true
		return ts
	}
	if e := s.Get("enum"); e.IsArray() {
		e.ForEach(func(_, v gjson.Result) bool {
			ts[schemaValueType(v)] = true
			return true
		})
		return ts
	}
	// a branch that says nothing makes oneOf and anyOf anything; allOf
	// is what its branches that do say
	for _, k := range []string{"oneOf", "anyOf", "allOf"} {
		bs := s.Get(k)
		if !bs.IsArray() {
			continue
		}
		known := false
		for _, b := range bs.Array() {
			bt := r.types(b)
			if len(bt) == 0 && k != "allOf" {
				return nil
			}
			for t := range bt {
				ts[t] = true
				known = true
			}
		}
		if known {
			return ts
		}
	}
	t := keywordType(s)
	if t == "" {
		return nil
	}
	ts[t] = true
	return ts
}

// keywordType is the type schema s's keywords say (properties: object,
// items: array, pattern: string, minimum: number), "" when they say none.
// An object's or an array's keywords come first: they hold schemas of
// their own, which a validator reads only under that type.
func keywordType(s gjson.Result) string {
	var t string
	s.ForEach(func(key, _ gjson.Result) bool {
		switch key.Str {
		case "properties", "required", "additionalProperties", "patternProperties", "minProperties", "maxProperties", "propertyNames", "dependentRequired", "dependentSchemas", "unevaluatedProperties":
			t = "object"
			return false
		case "items", "prefixItems", "minItems", "maxItems", "uniqueItems", "contains", "unevaluatedItems":
			t = "array"
		case "minLength", "maxLength", "pattern", "format", "contentEncoding", "contentMediaType":
			if t != "array" {
				t = "string"
			}
		case "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf":
			if t == "" {
				t = "number"
			}
		}
		return true
	})
	return t
}

func schemaValueType(v gjson.Result) string {
	switch v.Type {
	case gjson.String:
		return "string"
	case gjson.True, gjson.False:
		return "boolean"
	case gjson.Null:
		return "null"
	case gjson.Number:
		if strings.ContainsAny(v.Raw, ".eE") {
			return "number"
		}
		return "integer"
	}
	if v.IsArray() {
		return "array"
	}
	return "object"
}

func scalarType(v gjson.Result) string {
	if v.Type == gjson.Null || v.Type == gjson.JSON {
		return ""
	}
	return schemaValueType(v)
}

// enumType gives the common scalar type, and whether null was among
// the choices. Whole numbers alongside fractions count as numbers.
func enumType(values gjson.Result) (string, bool) {
	var t string
	var null bool
	values.ForEach(func(_, v gjson.Result) bool {
		if v.Type == gjson.Null {
			null = true
			return true
		}
		next := scalarType(v)
		switch {
		case next == "":
			t = ""
			return false
		case t == "" || t == next:
			t = next
		case t == "integer" && next == "number" || t == "number" && next == "integer":
			t = "number"
		default:
			t = ""
			return false
		}
		return true
	})
	return t, null
}
