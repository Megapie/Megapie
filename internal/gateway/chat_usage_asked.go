package gateway

import (
	"bytes"
	"encoding/json"

	"github.com/tidwall/gjson"
)

// A Chat stream's usage comes only to a request that asks for it
// (stream_options.include_usage), in a last chunk whose choices are []:
// https://platform.openai.com/docs/api-reference/chat/create. magpie books,
// prices and limits by it, so it asks every vendor. The client is given that
// chunk when it asked as well, and when it is another magpie, which books by
// what it is told.

// asksUsage is whether options, a Chat request's stream_options, ask for
// the stream's usage.
func asksUsage(options gjson.Result) bool { return options.Get("include_usage").Bool() }

const streamOptions = "stream_options"

// askingUsage is a streamed Chat body asking for its usage, with the
// client's other stream options. Options that are no object go as they
// came: what is wrong with them is the vendor's to say.
func askingUsage(body []byte) []byte {
	options := topGet(body, streamOptions)
	asking := json.RawMessage(`{"include_usage":true}`)
	switch {
	case asksUsage(options):
		return body
	case options.IsObject():
		asking = withTopMembers([]byte(options.Raw), map[string]any{"include_usage": true})
	case options.Type != gjson.Null:
		return body
	}
	return withTopMembers(body, map[string]any{streamOptions: asking})
}

// usageAlone is whether a line of b is a Chat chunk of usage and nothing a
// choice said, nor an error.
func usageAlone(b []byte) bool {
	for len(b) > 0 {
		line := nextLine(b)
		b = b[len(line):]
		data, ok := bytes.CutPrefix(line, []byte("data:"))
		if !ok || !bodyHasBytes(data, usageField) {
			continue
		}
		if usage, _, _ := topMember(data, "usage"); firstByte(usage) != '{' {
			continue
		}
		choices, _, _ := topMember(data, "choices")
		failed, _, _ := topMember(data, "error")
		if (firstByte(choices) != '[' || firstByte(choices[1:]) == ']') && (failed == nil || string(failed) == "null") {
			return true
		}
	}
	return false
}
