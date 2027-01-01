package gateway

import (
	"github.com/tidwall/gjson"
)

// toolsRequiredFilled is a body whose tool schemas give every object node
// its required (#3392). xAI validates each tool's schema and takes a
// required left out as null, refusing both; Claude Code leaves it out on
// the tools that take no arguments, and an MCP server's schema can say
// null. The schemas are found under every shape a body leaves magpie in:
// input_schema (Anthropic), parameters (Responses) and function's
// parameters (chat).
func toolsRequiredFilled(body []byte) []byte {
	if !bodyHas(body, `"tools"`) {
		return body
	}
	var edits []rawEdit
	eachToolSchema(body, func(root gjson.Result) {
		edits = requiredEdits(body, root, edits)
	})
	return spliceValues(body, edits)
}

func requiredEdits(body []byte, root gjson.Result, edits []rawEdit) []rawEdit {
	walkSchema(root, func(node gjson.Result) {
		r := node.Get("required")
		if r.Type != gjson.Null {
			return
		}
		if ofTypeObject(node.Get("type")) {
			if !r.Exists() {
				edits = addSchemaMember(edits, body, node, `"required":`, "[]")
			} else {
				edits = append(edits, rawEdit{r.Index, r.Index + len(r.Raw), r.Raw, "[]"})
			}
			return
		}
		if !r.Exists() {
			return
		}
		// A null required on a non-object goes with its comma. Children
		// of the same node can have changes of their own.
		start := node.Index
		raw, members, ok := topMembers(body[start : start+len(node.Raw)])
		if !ok {
			return
		}
		for _, cut := range memberCuts(raw, members, func(k, v []byte) bool { return keyIs(k, "required") && string(v) == "null" }) {
			edits = replaceValue(edits, body, raw[cut[0]:cut[1]], "")
		}
	})
	return edits
}

func ofTypeObject(typ gjson.Result) bool {
	if !typ.IsArray() {
		return typ.Str == "object"
	}
	found := false
	typ.ForEach(func(_, t gjson.Result) bool {
		found = t.Str == "object"
		return !found
	})
	return found
}
