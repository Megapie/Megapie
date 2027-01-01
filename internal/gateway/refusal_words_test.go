package gateway

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

const cannotHelp = "I can't help with that."

// A model that refuses says why in a field of its own on OpenAI's two APIs,
// Chat's refusal and Responses' refusal part. The client is shown the words
// whichever API it speaks, and however the provider sends them.
func TestRefusalReachesEveryClient(t *testing.T) {
	const item = `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"refusal","refusal":"` + cannotHelp + `"}]}`
	completed := func(output string) string {
		return `data: {"type":"response.completed","response":{"id":"r1","object":"response","model":"m1","status":"completed","output":[` + output + `],"usage":{"input_tokens":3,"output_tokens":9}}}`
	}
	for _, up := range []struct {
		name  string
		proto provider.Protocol
		f     *fake
	}{
		{"Chat, streamed", provider.Chat, &fake{reply: sse(
			`data: {"id":"c1","model":"m1","choices":[{"index":0,"delta":{"role":"assistant","content":"","refusal":null}}]}`,
			`data: {"id":"c1","model":"m1","choices":[{"index":0,"delta":{"refusal":"I can't "}}]}`,
			`data: {"id":"c1","model":"m1","choices":[{"index":0,"delta":{"refusal":"help with that."}}]}`,
			`data: {"id":"c1","model":"m1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":9,"total_tokens":12}}`, `data: [DONE]`)}},
		{"Chat, whole", provider.Chat, &fake{ctype: "application/json",
			reply: `{"id":"c1","object":"chat.completion","model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":null,"refusal":"` + cannotHelp + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":9,"total_tokens":12}}`}},
		{"Responses, streamed", provider.Responses, &fake{reply: sse(
			`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}}`,
			`data: {"type":"response.content_part.added","item_id":"msg_1","output_index":0,"content_index":0,"part":{"type":"refusal","refusal":""}}`,
			`data: {"type":"response.refusal.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"I can't "}`,
			`data: {"type":"response.refusal.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"help with that."}`,
			`data: {"type":"response.refusal.done","item_id":"msg_1","output_index":0,"content_index":0,"refusal":"`+cannotHelp+`"}`,
			`data: {"type":"response.output_item.done","output_index":0,"item":`+item+`}`, completed(item))}},
		{"Responses, the item alone", provider.Responses, &fake{reply: sse(`data: {"type":"response.output_item.done","output_index":0,"item":`+item+`}`, completed(""))}},
		{"Responses, at its end", provider.Responses, &fake{reply: sse(completed(item))}},
	} {
		speaking(t, up.proto, up.f)
		for _, c := range []struct {
			from                       provider.Protocol // whose own provider's reply is relayed as it came
			path, ask, whole, streamed string
		}{
			{provider.Chat, "/v1/chat/completions", `"messages":[{"role":"user","content":"hi"}]`, "choices.0.message.content", "choices.0.delta.content"},
			{provider.Responses, "/v1/responses", `"input":"hi"`, `output.#(type=="message").content.0.text`, `[@this].#(type=="response.output_text.delta").delta`},
			{provider.Anthropic, "/v1/messages", `"max_tokens":4000,"messages":[{"role":"user","content":"hi"}]`, "content.0.text", "delta.text"},
			{provider.Gemini, "/v1beta/models/fake/m1:", `"contents":[{"role":"user","parts":[{"text":"hi"}]}]`, "candidates.0.content.parts.0.text", "candidates.0.content.parts.0.text"},
			{"", "/api/chat", `"messages":[{"role":"user","content":"hi"}]`, "message.content", "message.content"},
		} {
			if c.from == up.proto {
				continue
			}
			for _, stream := range []bool{false, true} {
				if stream && up.f.ctype != "" && c.path != "/api/chat" {
					continue // a whole reply to a streamed ask is an error, whatever it says
				}
				path := c.path
				if strings.HasSuffix(path, ":") {
					path += map[bool]string{false: "generateContent", true: "streamGenerateContent?alt=sse"}[stream]
				}
				code, said := post(t, path, fmt.Sprintf(`{"model":"fake/m1","stream":%v,%s}`, stream, c.ask))
				got := gjson.Get(said, c.whole).String()
				if stream {
					got = ""
					for line := range strings.Lines(said) {
						if line = strings.TrimPrefix(strings.TrimSpace(line), "data: "); gjson.Valid(line) {
							got += gjson.Get(line, c.streamed).String()
						}
					}
				}
				if code != 200 || got != cannotHelp {
					t.Errorf("%s, to %s, stream %v: %d, shown %q in %s", up.name, c.path, stream, code, got, said)
				}
			}
		}
	}
}

// The refusal comes back with the next turn in the field it was given in,
// and the next model reads what was said.
func TestRefusalComesBack(t *testing.T) {
	const next = `{"role":"user","content":"why not?"}`
	for _, c := range []struct {
		name, path, body string
		from             provider.Protocol
	}{
		{"Chat's field", "/v1/chat/completions", `"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":null,"refusal":"` + cannotHelp + `"},` + next + `]`, provider.Chat},
		{"Chat's part", "/v1/chat/completions", `"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"refusal","refusal":"` + cannotHelp + `"}]},` + next + `]`, provider.Chat},
		{"Responses' part", "/v1/responses", `"input":[{"role":"user","content":"hi"},{"type":"message","id":"msg_1","status":"completed","role":"assistant","content":[{"type":"refusal","refusal":"` + cannotHelp + `"}]},` + next + `]`, provider.Responses},
	} {
		for proto, at := range map[provider.Protocol]string{provider.Chat: "messages.1.content", provider.Responses: "input.1.content.0.text",
			provider.Anthropic: "messages.1.content.0.text", provider.Gemini: "contents.1.parts.0.text"} {
			if proto == c.from {
				continue // relayed as it came
			}
			t.Run(c.name+" to "+string(proto), func(t *testing.T) {
				sent := translated(t, proto, c.path, `{"model":"fake/m1","stream":true,`+c.body+`}`)
				if got := gjson.Get(sent, at).String(); got != cannotHelp {
					t.Errorf("%s = %q in %s", at, got, sent)
				}
			})
		}
	}
}
