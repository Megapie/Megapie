package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// CodeArts' canned line, byte for byte as #5075's reply carried it
// (deepseek-v4.1-flash, 10 of 10 on one body) and #10389's ZCode showed it
// (kimi-k3 in group/kimi-3).
const codeArtsCanned = "作为一个人工智能语言模型，我还没学习如何回答这个问题，您可以向我问一些其它的问题，我会尽力帮您解决的。"

// codeArtsCannedStream is the line streamed as #5075's routing row read
// it (flow 1, its first text before the finish): one content chunk, then
// the finish, the usage and [DONE].
func codeArtsCannedStream(text, finish string) string {
	return sse(`data: {"id":"chatcmpl-as-5tivrpmrks","object":"chat.completion.chunk","model":"kimi-k3","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`,
		`data: {"id":"chatcmpl-as-5tivrpmrks","object":"chat.completion.chunk","model":"kimi-k3","choices":[{"index":0,"delta":{"content":"`+text+`"}}]}`,
		`data: {"id":"chatcmpl-as-5tivrpmrks","object":"chat.completion.chunk","model":"kimi-k3","choices":[{"index":0,"delta":{},"finish_reason":"`+finish+`"}]}`,
		`data: {"id":"chatcmpl-as-5tivrpmrks","object":"chat.completion.chunk","model":"kimi-k3","choices":[],"usage":{"prompt_tokens":44,"completion_tokens":47,"total_tokens":91}}`,
		`data: [DONE]`)
}

// codeArtsCannedWhole is #5075's reply as it was given, not streamed.
func codeArtsCannedWhole(finish string) string {
	return `{"choices":[{"finish_reason":"` + finish + `","index":0,"message":{"content":"` + codeArtsCanned + `","role":"assistant"}}],"created":1793706146,"id":"chatcmpl-as-5tivrpmrks","model":"codearts/deepseek-v4.1-flash","object":"chat.completion","usage":{"completion_tokens":47,"completion_tokens_details":{"reasoning_tokens":0},"prompt_tokens":44,"prompt_tokens_details":{"cache_write_tokens":0,"cached_tokens":0},"total_tokens":91}}`
}

// ZCode's ask: Anthropic Messages, streamed, no thinking asked for.
const zcodeAsk = `{"model":"group/g","max_tokens":1024,"stream":true,"messages":[{"role":"user","content":"继续"}]}`

var cannedClients = []struct{ name, path, ask string }{
	{"messages", "/v1/messages", zcodeAsk},
	{"chat", "/v1/chat/completions", chatStreamAsk},
	{"responses", "/v1/responses", codexAsk},
}

func TestCannedLineGoesToClient(t *testing.T) {
	for _, up := range []struct{ name, body string }{
		{"content_filter", codeArtsCannedStream(codeArtsCanned, "content_filter")},
		{"stop", codeArtsCannedStream(codeArtsCanned, "stop")},
		{"stop in its chunk", sse(`data: {"id":"c1","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`,
			`data: {"id":"c1","choices":[{"index":0,"delta":{"content":"`+codeArtsCanned+`\n"},"finish_reason":"stop"}]}`,
			`data: [DONE]`)},
		{"in pieces", sse(`data: {"id":"c1","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`,
			`data: {"id":"c1","choices":[{"index":0,"delta":{"content":"作为一个人工智能语言模型，"}}]}`,
			`data: {"id":"c1","choices":[{"index":0,"delta":{"content":"我还没学习如何回答这个问题，"}}]}`,
			`data: {"id":"c1","choices":[{"index":0,"delta":{"content":"您可以向我问一些其它的问题，我会尽力帮您解决的。"}}]}`,
			`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`data: [DONE]`)},
	} {
		for _, client := range cannedClients {
			t.Run(up.name+" to "+client.name, func(t *testing.T) {
				fresh(t)
				a := &scripted{replies: []reply{{200, "text/event-stream", up.body}}}
				b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
				scriptedOn(t, "a", provider.Chat, a)
				scriptedOn(t, "b", provider.Anthropic, b)
				orderedTestGroup(t, "m", "a/m", "b/m")
				s := New()
				code, body := sendTo(s, client.path, strings.Replace(client.ask, "group/g", "auto/m", 1))
				if code != 200 || a.n != 1 || b.n != 0 || strings.Contains(body, "from b") || !strings.Contains(body, "作为一个人工智能语言模型") || !strings.Contains(body, "其它的问题") {
					t.Fatalf("%d (a %d b %d): %s", code, a.n, b.n, body)
				}
				if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Rest != nil {
					t.Fatalf("tries: %+v", r.Tries)
				}
				if s.resting("a") {
					t.Fatal("the member that answered with the canned line was set aside")
				}
			})
		}
	}
}

func TestCannedLineGivenWholeGoesToClient(t *testing.T) {
	answer := `{"id":"c2","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"池子确实就是一种容器"},"finish_reason":"stop"}],"usage":{"prompt_tokens":44,"completion_tokens":9,"total_tokens":53}}`
	for _, finish := range []string{"content_filter", "stop"} {
		for _, client := range []struct{ name, path, ask string }{
			{"chat", "/v1/chat/completions", `{"model":"group/g","max_tokens":64,"stream":false,"messages":[{"role":"user","content":"池子就是装水的容器。"},{"role":"assistant","content":"池子"},{"role":"user","content":"继续"}]}`},
			{"messages", "/v1/messages", `{"model":"group/g","max_tokens":64,"messages":[{"role":"user","content":"继续"}]}`},
		} {
			t.Run(finish+" to "+client.name, func(t *testing.T) {
				fresh(t)
				a := &scripted{replies: []reply{{200, "application/json", codeArtsCannedWhole(finish)}}}
				b := &scripted{replies: []reply{{200, "application/json", answer}}}
				scriptedOn(t, "a", provider.Chat, a)
				scriptedOn(t, "b", provider.Chat, b)
				orderedTestGroup(t, "m", "a/m", "b/m")
				s := New()
				code, body := sendTo(s, client.path, strings.Replace(client.ask, "group/g", "auto/m", 1))
				if code != 200 || a.n != 1 || b.n != 0 || !strings.Contains(body, codeArtsCanned) || strings.Contains(body, "池子确实就是一种容器") {
					t.Fatalf("%d (a %d b %d): %s", code, a.n, b.n, body)
				}
				if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Rest != nil {
					t.Fatalf("tries: %+v", r.Tries)
				}
			})
		}
	}
}

func TestCannedLineAfterShownReasoningGoesToClient(t *testing.T) {
	thoughtThenCanned := sse(`data: {"id":"c1","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"first thought"}}]}`,
		`data: {"id":"c1","choices":[{"index":0,"delta":{"reasoning_content":" second thought"}}]}`,
		`data: {"id":"c1","choices":[{"index":0,"delta":{"content":"`+codeArtsCanned+`"}}]}`,
		`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":52,"total_tokens":55}}`,
		`data: [DONE]`)
	for _, client := range []struct{ name, path, ask string }{
		{"messages", "/v1/messages", claudeCodeAsk},
		{"chat", "/v1/chat/completions", chatStreamAsk},
		{"responses", "/v1/responses", codexAsk},
	} {
		t.Run(client.name, func(t *testing.T) {
			fresh(t)
			a := &scripted{replies: []reply{{200, "text/event-stream", thoughtThenCanned}}}
			b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
			scriptedOn(t, "a", provider.Chat, a)
			scriptedOn(t, "b", provider.Anthropic, b)
			orderedTestGroup(t, "m", "a/m", "b/m")
			s := New()
			code, body := sendTo(s, client.path, strings.Replace(client.ask, "group/g", "auto/m", 1))
			if code != 200 || a.n != 1 || b.n != 0 || !strings.Contains(body, "second thought") || !strings.Contains(body, codeArtsCanned) || strings.Contains(body, "from b") {
				t.Fatalf("%d (a %d b %d): %s", code, a.n, b.n, body)
			}
			if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Rest != nil {
				t.Fatalf("tries: %+v", r.Tries)
			}
		})
	}
}

// A reply that only begins with the line's words, or says them and goes
// on, is the model's: it reaches the agent whole, as it came, and nobody
// else is asked. Nor is another vendor's ordinary answer held up.
func TestCannedWordsThatSayMoreGoAsTheyCame(t *testing.T) {
	for _, up := range []struct {
		name, body, want string
		proto            provider.Protocol
	}{
		{"line and more", codeArtsCannedStream(codeArtsCanned+"不过池子确实就是一种容器。", "stop"), "不过池子确实就是一种容器", provider.Chat},
		{"its first words", codeArtsCannedStream("作为一个人工智能语言模型，", "stop"), "作为一个人工智能语言模型", provider.Chat},
		{"the line cut at its length", codeArtsCannedStream(codeArtsCanned, "length"), "作为一个人工智能", provider.Chat},
		{"an ordinary answer", chatStreamsAnswer, "a pool is a container", provider.Chat},
		{"another vendor's answer", anthropicAnswer, "from b", provider.Anthropic},
		{"the line, a call listed at the end", sse(`data: {"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}`,
			`data: {"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"delta":"`+codeArtsCanned+`"}`,
			`data: {"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"`+codeArtsCanned+`"}]},{"type":"function_call","id":"fc_1","call_id":"call_1","name":"exec_command","arguments":"{}","status":"completed"}],"usage":{"input_tokens":3,"output_tokens":5,"total_tokens":8}}}`),
			"exec_command", provider.Responses},
	} {
		for _, client := range cannedClients {
			t.Run(up.name+" to "+client.name, func(t *testing.T) {
				fresh(t)
				a := &scripted{replies: []reply{{200, "text/event-stream", up.body}}}
				b := &scripted{replies: []reply{{200, "text/event-stream", chatStreamsAnswer}}}
				scriptedOn(t, "a", up.proto, a)
				scriptedOn(t, "b", provider.Chat, b)
				orderedTestGroup(t, "m", "a/m", "b/m")
				s := New()
				code, body := sendTo(s, client.path, strings.Replace(client.ask, "group/g", "auto/m", 1))
				if code != 200 || a.n != 1 || b.n != 0 || !strings.Contains(body, up.want) {
					t.Fatalf("%d (a %d, b %d): %s", code, a.n, b.n, body)
				}
				if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Fail != "" {
					t.Fatalf("tries: %+v", r.Tries)
				}
			})
		}
	}
}

// With nobody behind it, the line is the vendor's reply and goes as it
// came, as every refusal of a group's last member does (#248).
func TestCannedLineFromTheLastMemberGoesAsItCame(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{200, "text/event-stream", codeArtsCannedStream(codeArtsCanned, "stop")}}}
	scriptedOn(t, "a", provider.Chat, a)

	s := New()
	code, body := sendTo(s, "/v1/messages", strings.Replace(zcodeAsk, "group/g", "a/m", 1))
	if code != 200 || a.n != 1 || !strings.Contains(body, "作为一个人工智能") {
		t.Fatalf("%d (a %d): %s", code, a.n, body)
	}
}
