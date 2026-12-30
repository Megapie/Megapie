package gateway

import (
	"bytes"

	"github.com/tidwall/gjson"
)

// geminiTypeLists writes each array-valued type ("type":
// ["number", "null"]) as the one type it holds, a null beside it
// as nullable, for a Gemini model (geminiTypes keys it on the model).
// Google's Schema takes one type a node, and a relay that turns a Chat,
// Responses or Messages body into Google's passes the list on, which its
// Proto API refuses: 400 "Proto field is not repeating, cannot start list"
// (iridite, #9460: Databricks AI Gateway's system.ai.gemini-4-neon;
// codermaybe: DoneHub's gemini-4-neon). Of two types or more the one the
// schema's keywords say is kept (items: array), else the first: Google
// turns away items on a string too. A list of null alone is left.
func geminiTypeLists(schema []byte, root gjson.Result) []byte {
	if !bytes.Contains(schema, []byte("[")) {
		return schema
	}
	var edits []rawEdit
	w := schemaWalk{keyword: func(node, key, v gjson.Result) bool {
		if key.Str == "type" && v.IsArray() && at(schema, key) && at(schema, v) {
			if text, ok := geminiTypeText(v, keywordType(node), node.Get("nullable").Exists()); ok {
				edits = replaceValue(edits, schema, schema[key.Index:v.Index+len(v.Raw)], text)
			}
		}
		return true
	}}
	w.walk(root)
	return editedBody(schema, edits)
}

// geminiTypeText is the one non-null type a list holds, the one said
// isn't "" or not in it, with nullable true when null was one of them and
// the schema says nothing of nullable itself; false when the list names
// no type but null.
func geminiTypeText(types gjson.Result, said string, hasNullable bool) (string, bool) {
	nullable, one := false, ""
	types.ForEach(func(_, t gjson.Result) bool {
		switch s := t.String(); {
		case s == "null":
			nullable = true
		case one == "" || s == said:
			one = s
		}
		return true
	})
	if one == "" {
		return "", false
	}
	suffix := ""
	if nullable && !hasNullable {
		suffix = `,"nullable":true`
	}
	return `"type":` + bytesStr(appendJSONString(nil, one)) + suffix, true
}
