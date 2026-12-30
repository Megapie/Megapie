package gateway

import (
	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
)

// Claude Code's tools that take no arguments can carry their schema with
// required as null; JSON Schema wants an array there, and a relay that
// validates each schema itself turns the whole request away for it
// ("Invalid schema for function 'CronList': at '/required': null is not of
// type \"array\""), its Chat API and its Messages alike (agentrouter's
// share one validator; it takes required as [] or left out, #9193). xAI's
// own API has had them filled from the start (xaiBody, #3392). Such an
// upstream is asked once more with every object node's required filled
// (toolsRequiredFilled), and so from then on for that provider on that API.

// requiredNullRefusal is an upstream refusing a tool's schema for a
// required that is null, named by its validator's path.
var requiredNullRefusal = lazyre.New(`(?i)required.{0,2}: null is not of type .{0,2}array`)

// requiredNullRefused is how unfit remembers a provider refusing one: the
// provider's validator, not a model, turns it away.
const requiredNullRefused = "tools[].required"

// fillsRequired reports whether p's requests on proto go with every tool
// schema's required filled.
func (s *Server) fillsRequired(p provider.Provider, proto provider.Protocol) bool {
	// xAI's own API gets them filled from the start (xaiBody)
	return p.VendorHost() != "api.x.ai" && !s.fits(p.ID, requiredNullRefused, proto)
}

// requiredFilledReq is a translated request whose tool schemas have every
// object node's required filled, and whether any was changed.
func requiredFilledReq(req *Request) (*Request, bool) {
	var tools []Tool
	for i, t := range req.Tools {
		s, changed := requiredFilledSchema(t.Schema)
		if !changed {
			continue
		}
		if tools == nil {
			tools = append([]Tool(nil), req.Tools...)
		}
		tools[i].Schema = s
	}
	if tools == nil {
		return req, false
	}
	r := *req
	r.Tools = tools
	return &r, true
}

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

func requiredFilledSchema(schema []byte) ([]byte, bool) {
	if !jsonValid(schema) {
		return schema, false
	}
	start := skipJSONSpace(schema, 0)
	root := gjson.Parse(bytesStr(schema[start:]))
	if !root.IsObject() {
		return schema, false
	}
	root.Index = start
	got := spliceValues(schema, requiredEdits(schema, root, nil))
	return got, !sameSlice(got, schema)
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
