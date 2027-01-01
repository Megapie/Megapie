package gateway

import (
	"encoding/json"
)

// A Responses API that knows OpenAI's first input items alone — messages,
// function calls, their outputs and reasoning — turns away a request
// carrying any other: a local Qwen server answers a Codex subagent's turn
// 400 "Unsupported input item: agent_message" (cyberestro on X), the item
// MultiAgentV2 hands a subagent its task in, Command Code's answers
// "unsupported_input_item" (#5181, #5259), and hy4-openai's
// "input[261].type must be one of: message, …" (#8008). A relay sends Codex's items as
// they came, so every such turn failed. The request is then translated
// on the same API, which reads an agent_message as the user's turn, a
// custom tool call as a function call, and leaves out what has no
// counterpart; and so from then on for that model, as a custom tool
// turned away is (custom_tool.go). The words are inputKindWords, which
// the compaction's summary ask reads too (inputKindRefused): that ask is
// left to its own way on, the conversation as text (inCompaction).

// hasOtherItem reports whether a Responses body's input carries an item
// other than a message, a function call, its output or reasoning.
func hasOtherItem(body []byte) bool {
	for _, t := range inputTypes(body) {
		switch t {
		case "", "message", "function_call", "function_call_output", "reasoning":
		default:
			return true
		}
	}
	return false
}

// inputTypes is the type of each item in a Responses body's input.
func inputTypes(body []byte) []string {
	if !bodyHas(body, `"input"`) {
		return nil
	}
	var q struct {
		Input json.RawMessage `json:"input"`
	}
	if decodeJSONView(body, &q) != nil {
		return nil
	}
	var items []struct {
		Type string `json:"type"`
	}
	if decodePart(q.Input, &items, shareRaw) != nil {
		return nil
	}
	types := make([]string, len(items))
	for i, it := range items {
		types[i] = it.Type
	}
	return types
}
