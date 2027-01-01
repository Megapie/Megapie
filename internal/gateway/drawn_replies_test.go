package gateway

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// catPNG is a 1x1 PNG, base64: the picture the models here draw.
const catPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// drawnIn is a reply of words and a picture, as each API whose models draw
// streams one: Gemini's own, OpenRouter's Chat, OpenAI's image tool.
var drawnIn = map[provider.Protocol]string{
	provider.Gemini: sse(`data: {"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"Here it is."},{"inlineData":{"mimeType":"image/png","data":"` + catPNG + `"}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":1290,"totalTokenCount":1302}}`),
	provider.Chat: sse(`data: {"id":"c1","model":"m1","choices":[{"index":0,"delta":{"role":"assistant","content":"Here it is."}}]}`,
		`data: {"id":"c1","model":"m1","choices":[{"index":0,"delta":{"images":[{"type":"image_url","image_url":{"url":"data:image/png;base64,`+catPNG+`"}}]}}]}`,
		`data: {"id":"c1","model":"m1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":1290,"total_tokens":1302}}`, `data: [DONE]`),
	provider.Responses: sse(`data: {"type":"response.output_text.delta","delta":"Here it is."}`,
		`data: {"type":"response.output_item.done","output_index":1,"item":{"type":"image_generation_call","id":"ig_1","status":"completed","output_format":"png","result":"`+catPNG+`"}}`,
		`data: {"type":"response.completed","response":{"id":"r1","model":"m1","status":"completed","usage":{"input_tokens":12,"output_tokens":1290}}}`),
}

// A picture a model draws reaches every client as its own API gives one,
// and a Messages client, whose API gives none, is told of it.
func TestDrawnPictureReachesEveryClient(t *testing.T) {
	const url = "data:image/png;base64," + catPNG
	for proto, reply := range drawnIn {
		speaking(t, proto, &fake{reply: reply})
		for _, c := range []struct {
			from      provider.Protocol // whose own provider's reply is relayed as it came
			path, ask string
			// where the picture, or what tells of it, is in the reply read
			// whole and in one of the events of the reply streamed
			whole, streamed, want string
		}{
			{provider.Chat, "/v1/chat/completions", `"messages":[{"role":"user","content":"draw a cat"}]`,
				"choices.0.message.images.0.image_url.url", "choices.0.delta.images.0.image_url.url", url},
			{provider.Responses, "/v1/responses", `"input":"draw a cat"`,
				`output.#(type=="image_generation_call").result`, `response.output.#(type=="image_generation_call").result`, catPNG},
			{provider.Anthropic, "/v1/messages", `"max_tokens":4000,"messages":[{"role":"user","content":"draw a cat"}]`,
				"content.1.text", "delta.text", "[attachment image/png]"},
			{provider.Gemini, "/v1beta/models/fake/m1:", `"contents":[{"role":"user","parts":[{"text":"draw a cat"}]}]`,
				"candidates.0.content.parts.1.inlineData.data", "candidates.0.content.parts.#.inlineData.data|0", catPNG},
			{"", "/api/chat", `"messages":[{"role":"user","content":"draw a cat"}]`, "message.images.0", "message.images.0", catPNG},
			{"", "/api/generate", `"prompt":"draw a cat"`, "image", "image", catPNG},
		} {
			if c.from == proto {
				continue
			}
			for _, stream := range []bool{false, true} {
				path := c.path
				if strings.HasSuffix(path, ":") {
					path += map[bool]string{false: "generateContent", true: "streamGenerateContent?alt=sse"}[stream]
				}
				code, said := post(t, path, fmt.Sprintf(`{"model":"fake/m1","stream":%v,%s}`, stream, c.ask))
				if code != 200 || !strings.Contains(said, "Here it is.") {
					t.Errorf("%s to %s, stream %v: %d %.300s", proto, c.path, stream, code, said)
					continue
				}
				got := gjson.Get(said, c.whole).String()
				if stream {
					got = ""
					for line := range strings.Lines(said) {
						line = strings.TrimPrefix(line, "data: ")
						if v := gjson.Get(line, c.streamed).String(); v == c.want && gjson.Valid(line) {
							got = v
						}
					}
				}
				if got != c.want {
					t.Errorf("%s to %s, stream %v: no %.40q at %s in %s", proto, c.path, stream, c.want, c.whole, said)
				}
			}
		}
	}
}

// A sound a Gemini model answers with is no picture: a client whose API
// gives none is told of it.
func TestSpokenReplyIsToldOf(t *testing.T) {
	speaking(t, provider.Gemini, &fake{reply: strings.ReplaceAll(drawnIn[provider.Gemini], "image/png", "audio/L16;rate=24000")})
	for path, ask := range map[string]string{
		"/v1/chat/completions": `"messages":[{"role":"user","content":"say it"}]`,
		"/v1/responses":        `"input":"say it"`,
		"/v1/messages":         `"max_tokens":4000,"messages":[{"role":"user","content":"say it"}]`,
	} {
		for _, stream := range []bool{false, true} {
			code, said := post(t, path, fmt.Sprintf(`{"model":"fake/m1","stream":%v,%s}`, stream, ask))
			if code != 200 || !strings.Contains(said, "[attachment audio/L16;rate=24000]") {
				t.Errorf("%s, stream %v: %d %s", path, stream, code, said)
			}
		}
	}
}

// What an Ollama reply can't hold, a picture left at a web address and the
// second of /api/generate's, it tells of.
func TestOllamaTellsOfAPictureItCannotHold(t *testing.T) {
	image := func(url string) string { return `{"type":"image_url","image_url":{"url":"` + url + `"}}` }
	png := image("data:image/png;base64," + catPNG)
	speaking(t, provider.Chat, &fake{reply: sse(
		`data: {"id":"c1","model":"m1","choices":[{"index":0,"delta":{"role":"assistant","images":[`+png+`,`+png+`]}}]}`,
		`data: {"id":"c1","model":"m1","choices":[{"index":0,"delta":{"images":[`+image("https://cdn.test/cat.png")+`]}}]}`,
		`data: {"id":"c1","model":"m1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, `data: [DONE]`)})
	for path, c := range map[string]struct{ ask, held, told, want string }{
		"/api/chat":     {`"messages":[{"role":"user","content":"draw a cat"}]`, "message.images.1", "message.content", "[attachment image: https://cdn.test/cat.png]"},
		"/api/generate": {`"prompt":"draw a cat"`, "image", "response", "[attachment image/png][attachment image: https://cdn.test/cat.png]"},
	} {
		code, said := post(t, path, `{"model":"fake/m1","stream":false,`+c.ask+`}`)
		if code != 200 || gjson.Get(said, c.held).String() != catPNG || gjson.Get(said, c.told).String() != c.want || gjson.Get(said, "message.images.2").Exists() {
			t.Errorf("%s: %d %s", path, code, said)
		}
	}
}

// The picture comes back with the next turn, as the client was given it: a
// Gemini model sees it where it drew it, and another is told of it.
func TestDrawnPictureComesBack(t *testing.T) {
	const url = "data:image/png;base64," + catPNG
	for path, ask := range map[string]string{
		"/v1/chat/completions": `{"model":"fake/m1","messages":[{"role":"user","content":"draw a cat"},{"role":"assistant","content":"Here it is.","images":[{"type":"image_url","image_url":{"url":"` + url + `"},"index":0}]},{"role":"user","content":"make it blue"}]}`,
		"/v1/responses":        `{"model":"fake/m1","input":[{"role":"user","content":"draw a cat"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Here it is."}]},{"type":"image_generation_call","id":"ig_1","status":"completed","result":"` + catPNG + `"},{"role":"user","content":"make it blue"}]}`,
		"/api/chat":            `{"model":"fake/m1","messages":[{"role":"user","content":"draw a cat"},{"role":"assistant","content":"Here it is.","images":["` + catPNG + `"]},{"role":"user","content":"make it blue"}]}`,
	} {
		sent := translated(t, provider.Gemini, path, ask)
		if got := gjson.Get(sent, "contents.1.parts").Raw; gjson.Get(got, "0.text").String() != "Here it is." ||
			gjson.Get(got, "1.inlineData.data").String() != catPNG || gjson.Get(got, "1.inlineData.mimeType").String() != "image/png" {
			t.Errorf("%s: the picture isn't in the model's turn: %s", path, sent)
		}
		if gjson.Get(sent, "contents.1.parts.1.thoughtSignature").String() == "" {
			t.Errorf("%s: the picture goes back unsigned, which Gemini 3 refuses: %s", path, sent)
		}
	}
	const gemini = `{"contents":[{"role":"user","parts":[{"text":"draw a cat"}]},{"role":"model","parts":[{"text":"Here it is."},{"inlineData":{"mimeType":"image/png","data":"` + catPNG + `"}}]},{"role":"user","parts":[{"text":"make it blue"}]}]}`
	for proto, turn := range map[provider.Protocol]string{
		provider.Chat: "messages.1.content", provider.Responses: "input.1.content", provider.Anthropic: "messages.1.content",
	} {
		sent := translated(t, proto, "/v1beta/models/fake/m1:generateContent", gemini)
		got := gjson.Get(sent, turn)
		if !strings.Contains(got.Raw, "Here it is.") || !strings.Contains(got.Raw, "[attachment image/png]") || strings.Contains(sent, catPNG) {
			t.Errorf("%s: the model's turn is %s", proto, got.Raw)
		}
		if !json.Valid([]byte(sent)) {
			t.Errorf("%s: not JSON: %s", proto, sent)
		}
	}
}
