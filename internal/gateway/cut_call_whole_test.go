package gateway

import (
	"io"
	"net/http"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// A reply that ran out of length in the middle of a tool call's arguments,
// asked for as one body: the words before the call and why it stopped are
// the client's, as in a stream. An API whose arguments are an object is
// given the half as text inside one; Responses is given whole calls only,
// as its stream gives them.
func TestWholeReplyWithACallCutAtItsLength(t *testing.T) {
	const half = `{"cmd":"printf 'abc`
	for client, want := range map[provider.Protocol]map[string]string{
		provider.Chat: {
			"choices.0.message.content":                         "Writing the file now.",
			"choices.0.finish_reason":                           "length",
			"choices.0.message.tool_calls.0.function.arguments": half,
			"usage.completion_tokens":                           "2000",
		},
		provider.Anthropic: {
			"content.0.text":        "Writing the file now.",
			"stop_reason":           "max_tokens",
			"content.1.name":        "run",
			"content.1.input.input": half,
			"usage.output_tokens":   "2000",
		},
		provider.Gemini: {
			"candidates.0.content.parts.0.text":                    "Writing the file now.",
			"candidates.0.finishReason":                            "MAX_TOKENS",
			"candidates.0.content.parts.1.functionCall.name":       "run",
			"candidates.0.content.parts.1.functionCall.args.input": half,
			"usageMetadata.candidatesTokenCount":                   "2000",
		},
		provider.Responses: {
			"output.0.content.0.text":   "Writing the file now.",
			"status":                    "incomplete",
			"incomplete_details.reason": "max_output_tokens",
			"output.#":                  "1",
			"usage.output_tokens":       "2000",
		},
	} {
		t.Run(string(client), func(t *testing.T) {
			wholeVendor(t, provider.Chat, func(w http.ResponseWriter, _ int32) {
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"id":"c","object":"chat.completion","created":1700000000,"model":"m1","choices":[{"index":0,"finish_reason":"length",
					"message":{"role":"assistant","content":"Writing the file now.","tool_calls":[{"id":"call_1","type":"function","function":{"name":"run","arguments":`+jsonOf(half)+`}}]}}],
					"usage":{"prompt_tokens":3,"completion_tokens":2000,"total_tokens":2003}}`)
			})
			code, body := post(t, wholeAsks[client].path, wholeAsks[client].body)
			for at, v := range want {
				if got := gjson.Get(body, at).String(); code != 200 || got != v {
					t.Errorf("%s: %q, want %q; the client got %d: %s", at, got, v, code, body)
				}
			}
		})
	}
}
