package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// okIn is a reply that says "ok", as each API streams one.
var okIn = map[provider.Protocol]string{
	provider.Chat: sse(`data: {"id":"c1","model":"m1","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`, `data: [DONE]`),
	provider.Responses: sse(`data: {"type":"response.output_text.delta","delta":"ok"}`,
		`data: {"type":"response.completed","response":{"id":"r1","model":"m1","status":"completed","usage":{"input_tokens":3,"output_tokens":1}}}`),
	provider.Anthropic: sse(`data: {"type":"message_start","message":{"id":"msg_1","model":"m1","usage":{"input_tokens":3,"output_tokens":0}}}`,
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`,
		`data: {"type":"content_block_stop","index":0}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
		`data: {"type":"message_stop"}`),
	provider.Gemini: sse(`data: {"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":1,"totalTokenCount":4}}`),
}

// speaking serves f as the provider "fake", which speaks proto alone.
func speaking(t *testing.T, proto provider.Protocol, f *fake) {
	t.Helper()
	fresh(t)
	noRests()
	up := httptest.NewServer(f)
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "fake", Name: "Fake", Key: "k", Models: []string{"m1", "claude-opus-5-5", "gemini-3.8-flash"}}
	switch proto {
	case provider.Chat:
		p.Chat = up.URL + "/v1"
	case provider.Responses:
		p.Responses = up.URL + "/v1"
	case provider.Anthropic:
		p.Anthropic = up.URL
	case provider.Gemini:
		p.Gemini = up.URL + "/v1beta"
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
}

// translated is what a provider that speaks proto alone was sent for a
// client's body on path, which the client must be answered.
func translated(t *testing.T, proto provider.Protocol, path, body string) string {
	t.Helper()
	f := &fake{reply: okIn[proto]}
	speaking(t, proto, f)
	if code, said := post(t, path, body); code != 200 || !strings.Contains(said, "ok") {
		t.Fatalf("the client got %d %.400s", code, said)
	}
	return string(f.got)
}

// What the APIs document as a message's or a tool result's content reaches
// the model whichever API its provider speaks: the words of a search result
// or a document as text, and a file as the other API's own file, or told of
// where it has none (README: 协议转换以外尽量保留原文).
func TestBlocksReachEveryAPI(t *testing.T) {
	const (
		pdf  = "JVBERi0xLjQKJVdPUkQK"
		png  = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
		link = "https://example.com/files/report.pdf?sig=1"

		found   = `{"type":"search_result","source":"https://docs.example.com/refunds","title":"Refunds","content":[{"type":"text","text":"Refunds take 5 days."},{"type":"text","text":"Cards take 10."}],"citations":{"enabled":true}}`
		notes   = `{"type":"document","title":"Minutes","context":"Board, May","source":{"type":"content","content":[{"type":"text","text":"Ann opened."},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + png + `"}},{"type":"text","text":"Bob closed."}]}}`
		plain   = `{"type":"document","title":"Readme","source":{"type":"text","media_type":"text/plain","data":"Run make."}}`
		scan    = `{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"` + pdf + `"}}`
		photo   = `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + png + `"}}`
		foundIn = "Refunds\nhttps://docs.example.com/refunds\n\nRefunds take 5 days.\n\nCards take 10."
	)
	said := func(blocks string) string {
		return `{"model":"fake/m1","max_tokens":4000,"messages":[{"role":"user","content":[{"type":"text","text":"Read:"},` + blocks + `,{"type":"text","text":"Sum up."}]}]}`
	}
	result := func(blocks string) string {
		return `{"model":"fake/m1","max_tokens":4000,"messages":[{"role":"user","content":"read it"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"read","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[` + blocks + `]}]}],"tools":[{"name":"read","input_schema":{"type":"object"}}]}`
	}
	input := func(items string) string { return `{"model":"fake/m1","input":[` + items + `]}` }
	output := func(parts string) string {
		return input(`{"type":"message","role":"user","content":"read it"},{"type":"function_call","call_id":"call_1","name":"read","arguments":"{}"},{"type":"function_call_output","call_id":"call_1","output":[` + parts + `]}`)
	}
	const messages, responses, chat = "/v1/messages", "/v1/responses", "/v1/chat/completions"
	fileIn := `{"type":"input_file","filename":"a.pdf","file_data":"data:application/pdf;base64,` + pdf + `"}`
	linkIn := `{"type":"input_file","file_url":"` + link + `"}`
	for name, c := range map[string]struct {
		path, body string
		to         provider.Protocol
		want       map[string]string // what the provider is sent, by its place
	}{
		"a search result to Chat": {messages, said(found), provider.Chat,
			map[string]string{"messages.0.content": "Read:\n\n" + foundIn + "\n\nSum up."}},
		"a search result to Gemini": {messages, said(found), provider.Gemini,
			map[string]string{"contents.0.parts.1.text": foundIn, "contents.0.parts.2.text": "Sum up."}},
		"a search result to Responses": {messages, said(found), provider.Responses,
			map[string]string{"input.0.content.1.text": foundIn}},
		"a search result a tool returned, beside an image": {messages, result(`{"type":"text","text":"2 found"},` + found + `,` + photo), provider.Gemini,
			map[string]string{"contents.2.parts.0.functionResponse.response.output": "2 found\n\n" + foundIn, "contents.2.parts.1.inlineData.data": png}},
		"a document of blocks to Chat": {messages, said(notes), provider.Chat,
			map[string]string{"messages.0.content.1.text": "Minutes\nBoard, May\n\nAnn opened.\n\nBob closed.", "messages.0.content.2.image_url.url": "data:image/png;base64," + png}},
		"a document of blocks a tool returned": {messages, result(notes), provider.Responses,
			map[string]string{"input.2.output.0.text": "Minutes\nBoard, May\n\nAnn opened.\n\nBob closed.", "input.2.output.1.image_url": "data:image/png;base64," + png}},
		"a document's title to Chat": {messages, said(plain), provider.Chat,
			map[string]string{"messages.0.content": "Read:\n\nReadme\n\nRun make.\n\nSum up."}},
		"a PDF a tool returned, to Gemini": {messages, result(`{"type":"text","text":"1 page"},` + scan), provider.Gemini,
			map[string]string{"contents.2.parts.0.functionResponse.name": "read", "contents.2.parts.1.inlineData.data": pdf, "contents.2.parts.1.inlineData.mimeType": "application/pdf"}},
		"a PDF a tool returned, to Responses": {messages, result(`{"type":"text","text":"1 page"},` + scan), provider.Responses,
			map[string]string{"input.2.output.0.text": "1 page\n[attachment application/pdf]", "input.2.output.1.type": "input_file", "input.2.output.1.file_data": "data:application/pdf;base64," + pdf}},
		"a PDF a tool returned, to Chat": {messages, result(`{"type":"text","text":"1 page"},` + scan), provider.Chat,
			map[string]string{"messages.2.content": "1 page\n[attachment application/pdf]"}},
		"a PDF a function returned, to Messages": {responses, output(fileIn), provider.Anthropic,
			map[string]string{"messages.2.content.0.content.1.type": "document", "messages.2.content.0.content.1.source.data": pdf, "messages.2.content.0.content.1.source.media_type": "application/pdf"}},
		"a PDF a function returned, to Gemini": {responses, output(fileIn), provider.Gemini,
			map[string]string{"contents.2.parts.1.inlineData.data": pdf}},
		"a file's address a function returned": {responses, output(linkIn), provider.Gemini,
			map[string]string{"contents.2.parts.1.fileData.fileUri": link, "contents.2.parts.1.fileData.mimeType": "application/pdf"}},
		"a file's address to Gemini": {responses, input(`{"type":"message","role":"user","content":[` + linkIn + `,{"type":"input_text","text":"Sum up."}]}`), provider.Gemini,
			map[string]string{"contents.0.parts.0.fileData.fileUri": link, "contents.0.parts.0.fileData.mimeType": "application/pdf"}},
		"a file's address to Chat": {responses, input(`{"type":"message","role":"user","content":[` + linkIn + `]}`), provider.Chat,
			map[string]string{"messages.0.content": "[attachment application/pdf: " + link + "]"}},
		"a file's address, an item of its own": {responses, input(linkIn + `,{"type":"message","role":"user","content":"Sum up."}`), provider.Gemini,
			map[string]string{"contents.0.parts.0.fileData.fileUri": link}},
		"a file's address in a Chat file": {chat, `{"model":"fake/m1","messages":[{"role":"user","content":[{"type":"file","file":{"filename":"a.pdf","file_data":"` + link + `"}},{"type":"text","text":"Sum up."}]}]}`, provider.Gemini,
			map[string]string{"contents.0.parts.0.fileData.fileUri": link, "contents.0.parts.0.fileData.mimeType": "application/pdf"}},
	} {
		t.Run(name, func(t *testing.T) {
			sent := translated(t, c.to, c.path, c.body)
			for at, want := range c.want {
				if got := gjson.Get(sent, at).String(); strings.TrimSpace(got) != want {
					t.Errorf("%s = %q, want %q; the provider was sent %.1200s", at, got, want, sent)
				}
			}
		})
	}
}

// A source of the wrong shape is still the client's mistake, said as one.
func TestImageSourceMustBeAnObject(t *testing.T) {
	fresh(t)
	setup(t, provider.Chat, &fake{reply: okIn[provider.Chat]})
	code, said := post(t, "/v1/messages", `{"model":"fake/m1","max_tokens":9,"messages":[{"role":"user","content":[{"type":"image","source":"https://example.com/a.png"}]}]}`)
	if code != 400 || !strings.Contains(said, "invalid message content") {
		t.Fatalf("got %d %s", code, said)
	}
}

// A call the model made before, and its result, reach it whichever way the
// Chat client writes them: OpenAI's function_call with a message of role
// "function", from before tool_calls, and a custom tool's call.
func TestChatHistoryCallsReachEveryAPI(t *testing.T) {
	const input = "Paris \"FR\"\n"
	quoted, _ := json.Marshal(input)
	for name, c := range map[string]struct{ call, result, arg, want string }{
		"function_call": {`"function_call":{"name":"weather","arguments":"{\"city\":\"Paris\"}"}`,
			`{"role":"function","name":"weather","content":"SUNNY 21C"}`, "city", "Paris"},
		"custom": {`"tool_calls":[{"id":"call_1","type":"custom","custom":{"name":"weather","input":` + string(quoted) + `}}]`,
			`{"role":"tool","tool_call_id":"call_1","content":"SUNNY 21C"}`, "input", input},
	} {
		ask := func(more string) string {
			return `{"model":"fake/m1","messages":[{"role":"user","content":"weather?"},{"role":"assistant","content":null,` + c.call + `},` + c.result + more + `],
				"tools":[{"type":"custom","custom":{"name":"weather"}}]}`
		}
		for _, to := range []struct {
			proto                                provider.Protocol
			name, args, id, answered, said, more string
		}{
			{provider.Anthropic, "messages.1.content.0.name", "messages.1.content.0.input", "messages.1.content.0.id",
				"messages.2.content.0.tool_use_id", "messages.2.content.0.content", "messages.3.role"},
			{provider.Responses, "input.1.name", "input.1.arguments", "input.1.call_id",
				"input.2.call_id", "input.2.output", "input.3.role"},
			{provider.Gemini, "contents.1.parts.0.functionCall.name", "contents.1.parts.0.functionCall.args", "contents.1.parts.0.functionCall.name",
				"contents.2.parts.0.functionResponse.name", "contents.2.parts.0.functionResponse.response.output", "contents.3.role"},
			{provider.Chat, "messages.1.tool_calls.0.function.name", "messages.1.tool_calls.0.function.arguments", "messages.1.tool_calls.0.id",
				"messages.2.tool_call_id", "messages.2.content", "messages.3.role"},
		} {
			sent := translated(t, to.proto, "/v1/chat/completions", ask(""))
			at := func(path string) string { return gjson.Get(sent, path).String() }
			if at(to.name) != "weather" || gjson.Get(at(to.args), c.arg).String() != c.want {
				t.Errorf("%s to %s: the call is %q %s in %s", name, to.proto, at(to.name), at(to.args), sent)
			}
			if at(to.id) == "" || at(to.answered) != at(to.id) || at(to.said) != "SUNNY 21C" {
				t.Errorf("%s to %s: the result %q answers %q, not %q: %s", name, to.proto, at(to.said), at(to.answered), at(to.id), sent)
			}
			// the next turn names the call as this one did, for the
			// provider's prompt cache
			id := at(to.id)
			sent = translated(t, to.proto, "/v1/chat/completions", ask(`,{"role":"assistant","content":"Sunny."},{"role":"user","content":"thanks"}`))
			if at(to.id) != id || !gjson.Get(sent, to.more).Exists() {
				t.Errorf("%s to %s: the call was %q and is %q in the next turn", name, to.proto, id, at(to.id))
			}
		}
	}
}

// Google's SDK keeps each chunk of a streamed reply as a content of its own
// and sends them all back with the next turn (@google/genai 3.6.1's ai.chats,
// whose body this is): the model is shown the one reply it gave, its blank
// line too.
func TestReplySentBackInChunksIsWhole(t *testing.T) {
	const said = "First paragraph.\n\nSecond paragraph."
	contents := `{"parts":[{"text":"hi"}],"role":"user"},{"parts":[{"text":"First "}],"role":"model"},{"parts":[{"text":"paragraph."}],"role":"model"},` +
		`{"parts":[{"text":"\n\n"}],"role":"model"},{"parts":[{"text":"Second "}],"role":"model"},{"parts":[{"text":"paragraph."}],"role":"model"},{"parts":[{"text":""}],"role":"model"}`
	for _, c := range []struct {
		proto            provider.Protocol
		turns, role, one string
	}{
		{provider.Chat, "messages", "assistant", "content"},
		{provider.Anthropic, "messages", "assistant", "content.0.text"},
		{provider.Responses, "input", "assistant", "content.0.text"},
	} {
		sent := translated(t, c.proto, "/v1beta/models/fake/m1:generateContent", `{"contents":[`+contents+`,{"parts":[{"text":"go on"}],"role":"user"}]}`)
		turns := gjson.Get(sent, c.turns).Array()
		if len(turns) != 3 || turns[1].Get("role").String() != c.role || turns[1].Get(c.one).String() != said || turns[1].Get("content.1").Exists() {
			t.Errorf("%s: want one %s message saying %q in %s", c.proto, c.role, said, sent)
		}
	}
	// what it thought, and the call it ended with, stay what they are
	sent := translated(t, provider.Chat, "/v1beta/models/fake/m1:generateContent", `{"contents":[{"parts":[{"text":"hi"}],"role":"user"},{"parts":[{"text":"Let me ","thought":true}],"role":"model"},{"parts":[{"text":"look.","thought":true}],"role":"model"},`+
		`{"parts":[{"text":"Looking"}],"role":"model"},{"parts":[{"text":" now."}],"role":"model"},{"parts":[{"functionCall":{"id":"c1","name":"look","args":{"at":"a.go"}}}],"role":"model"},`+
		`{"parts":[{"functionResponse":{"id":"c1","name":"look","response":{"output":"package a"}}}],"role":"user"}]}`)
	if turn := gjson.Get(sent, "messages.1"); turn.Get("content").String() != "Looking now." || turn.Get("tool_calls.0.function.name").String() != "look" ||
		gjson.Get(sent, "messages.2.tool_call_id").String() != turn.Get("tool_calls.0.id").String() || strings.Contains(turn.Get("content").String(), "Let me") {
		t.Errorf("the turn is %s in %s", turn.Raw, sent)
	}
}

// Messages takes no block of blanks alone: a blank line a client sends as a
// part of its own still stands between the two it parts.
func TestBlankPartReachesMessages(t *testing.T) {
	const parts = `[{"type":"text","text":"First paragraph."},{"type":"text","text":"\n\n"},{"type":"text","text":"Second paragraph."}]`
	sent := translated(t, provider.Anthropic, "/v1/chat/completions", `{"model":"fake/m1","messages":[{"role":"user","content":`+parts+`},{"role":"assistant","content":`+parts+`},{"role":"user","content":"go on"}]}`)
	for i, m := range gjson.Get(sent, "messages").Array()[:2] {
		said := ""
		for _, b := range m.Get("content").Array() {
			if said += b.Get("text").String(); strings.TrimSpace(b.Get("text").String()) == "" {
				t.Errorf("message %d has a block of blanks: %s", i, sent)
			}
		}
		if said != "First paragraph.\n\nSecond paragraph." {
			t.Errorf("message %d says %q", i, said)
		}
	}
}

// How a client asks a model to sample goes to each API that has a field for
// it, whichever API the client speaks, and to one that has none not at all.
func TestSamplingReachesEveryAPIThatHasIt(t *testing.T) {
	const (
		chat   = `{"model":"fake/m1","stream":true,"seed":42,"frequency_penalty":0.5,"presence_penalty":0.25,"top_k":20,"messages":[{"role":"user","content":"hi"}]}`
		ollama = `{"model":"fake/m1","stream":true,"options":{"seed":42,"frequency_penalty":0.5,"presence_penalty":0.25,"top_k":20},"messages":[{"role":"user","content":"hi"}]}`
		gemini = `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"seed":42,"frequencyPenalty":0.5,"presencePenalty":0.25,"topK":20}}`
		msgs   = `{"model":"fake/m1","stream":true,"max_tokens":777,"top_k":20,"messages":[{"role":"user","content":"hi"}]}`
		toGem  = "/v1beta/models/fake/m1:streamGenerateContent?alt=sse"
	)
	inGemini := map[string]string{"generationConfig.seed": "42", "generationConfig.frequencyPenalty": "0.5", "generationConfig.presencePenalty": "0.25", "generationConfig.topK": "20"}
	inChat := map[string]string{"seed": "42", "frequency_penalty": "0.5", "presence_penalty": "0.25"}
	inMessages := map[string]string{"top_k": "20"}
	for _, c := range []struct {
		name, path, body string
		up               provider.Protocol
		want             map[string]string
	}{
		{"Chat", "/v1/chat/completions", chat, provider.Gemini, inGemini},
		{"Chat", "/v1/chat/completions", chat, provider.Anthropic, inMessages},
		{"Chat", "/v1/chat/completions", chat, provider.Responses, nil},
		{"Ollama", "/api/chat", ollama, provider.Gemini, inGemini},
		{"Ollama", "/api/chat", ollama, provider.Anthropic, inMessages},
		{"Ollama", "/api/chat", ollama, provider.Chat, inChat},
		{"Gemini", toGem, gemini, provider.Chat, inChat},
		{"Gemini", toGem, gemini, provider.Anthropic, inMessages},
		{"Messages", "/v1/messages", msgs, provider.Gemini, map[string]string{"generationConfig.topK": "20"}},
		// Messages takes no top_k while the model thinks
		{"Gemini, thinking", toGem, strings.Replace(gemini, `"seed"`, `"thinkingConfig":{"thinkingLevel":"HIGH"},"seed"`, 1), provider.Anthropic, nil},
		// Gemini's seed is an int32, Chat's is not
		{"Chat, a long seed", "/v1/chat/completions", `{"model":"fake/m1","stream":true,"seed":4294967338,"messages":[{"role":"user","content":"hi"}]}`, provider.Gemini,
			map[string]string{"generationConfig.seed": "42"}},
		// what many clients send with every request, asking nothing
		{"Chat, no penalty", "/v1/chat/completions", `{"model":"fake/m1","stream":true,"frequency_penalty":0,"presence_penalty":0.0,"messages":[{"role":"user","content":"hi"}]}`, provider.Gemini, nil},
	} {
		t.Run(c.name+" to "+string(c.up), func(t *testing.T) {
			sent := translated(t, c.up, c.path, c.body)
			for _, f := range []string{"seed", "frequency_penalty", "presence_penalty", "top_k", "options",
				"generationConfig.seed", "generationConfig.frequencyPenalty", "generationConfig.presencePenalty", "generationConfig.topK"} {
				if got := gjson.Get(sent, f).Raw; got != c.want[f] {
					t.Errorf("%s = %q, want %q in %s", f, got, c.want[f], sent)
				}
			}
		})
	}
}

// A function the client wants called strictly to its schema says so on
// Chat too, and one it doesn't says nothing, as before.
func TestStrictToolReachesChat(t *testing.T) {
	sent := translated(t, provider.Chat, "/v1/responses", `{"model":"fake/m1","stream":true,"input":"hi","tools":[`+
		`{"type":"function","name":"read","strict":true,"parameters":{"type":"object","properties":{"path":{"type":"string"}},"required":["path"],"additionalProperties":false}},`+
		`{"type":"function","name":"list","strict":false,"parameters":{"type":"object","properties":{}}}]}`)
	if got := gjson.Get(sent, "tools.#.function.strict").Raw; got != "[true]" || !gjson.Get(sent, "tools.0.function.strict").Bool() {
		t.Errorf("strict = %s, want it on the first tool alone in %s", got, sent)
	}
}

func TestCarriedFieldTurnedAway(t *testing.T) {
	const gemini = "/v1beta/models/fake/m1:streamGenerateContent?alt=sse"
	for _, c := range []struct {
		name       string
		up         provider.Protocol
		path, body string
		field      string // in what the provider is sent
		says       string
	}{
		// docs.cloud.google.com/gemini/platform/models/guides/gemini-3-5-flash-lite
		{"Gemini's penalties", provider.Gemini, "/v1/chat/completions", `{"model":"fake/m1","stream":true,"frequency_penalty":0.5,"presence_penalty":0.25,"messages":[{"role":"user","content":"hi"}]}`,
			"Penalty", `{"error":{"code":400,"message":"Penalty is not enabled for this model","status":"INVALID_ARGUMENT"}}`},
		{"a seed on Chat", provider.Chat, gemini, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"seed":42}}`,
			`"seed"`, `{"error":{"message":"Unsupported parameter: 'seed' is not supported with this model.","type":"invalid_request_error","param":"seed","code":"unsupported_parameter"}}`},
		{"top_k on Messages", provider.Anthropic, gemini, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"topK":20}}`,
			`"top_k"`, `{"type":"error","error":{"type":"invalid_request_error","message":"top_k: Extra inputs are not permitted"}}`},
		{"a tool's strict", provider.Chat, "/v1/responses", `{"model":"fake/m1","stream":true,"input":"hi","tools":[{"type":"function","name":"read","strict":true,"parameters":{"type":"object","properties":{}}}]}`,
			`"strict"`, `{"error":{"message":"Unsupported Chat Completions API field: tools[0].function.strict"}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			turned := 0
			f := &fake{reply: okIn[c.up], refuse: func(body []byte) (int, string) {
				if strings.Contains(string(body), c.field) {
					turned++
					return 400, c.says
				}
				return 0, ""
			}}
			speaking(t, c.up, f)
			srv := New()
			for range 2 {
				if code, said := postTo(t, srv, c.path, c.body); code != 400 || gjson.Get(said, "error.message").String() != gjson.Get(c.says, "error.message").String() {
					t.Fatalf("the client got %d %.400s", code, said)
				}
			}
			if turned != 2 || f.calls != 2 {
				t.Errorf("turned away %d of %d requests, want both of two", turned, f.calls)
			}
		})
	}
}
