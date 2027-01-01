package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

const textCallTools = `"tools":[{"type":"function","function":{"name":"bash","parameters":{"type":"object"}}},{"type":"function","function":{"name":"edit","parameters":{"type":"object"}}}]`

// chunkOf is a Chat chunk saying text.
func chunkOf(text string) string {
	b, _ := json.Marshal(text)
	return `data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":` + string(b) + `},"finish_reason":null}]}`
}

const stopChunk = `data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`

// relayedChat streams up through the gateway to a Chat client whose
// request is body, and gives back the text, the calls (name → arguments)
// and the finish reason the client read.
func relayedChat(t *testing.T, body string, up ...string) (text string, calls map[string]string, finish, raw string) {
	t.Helper()
	fresh(t)
	a := &scripted{replies: []reply{{200, "text/event-stream", sse(append(up, `data: [DONE]`)...)}}}
	scriptedOn(t, "a", provider.Chat, a)
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	raw = rec.Body.String()
	calls = map[string]string{}
	var names []string
	for _, line := range strings.Split(raw, "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var ch struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int `json:"index"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &ch); err != nil {
			t.Fatalf("unreadable chunk %q: %v", data, err)
		}
		for _, c := range ch.Choices {
			text += c.Delta.Content
			for _, tc := range c.Delta.ToolCalls {
				if tc.Function.Name != "" {
					names = append(names, tc.Function.Name)
				}
				if len(names) == 0 {
					continue // a fragment with no name before it
				}
				calls[names[len(names)-1]] += tc.Function.Arguments
			}
			if c.FinishReason != nil {
				finish = *c.FinishReason
			}
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(raw), "data: [DONE]") {
		t.Fatalf("stream didn't end with [DONE]: %s", raw)
	}
	return text, calls, finish, raw
}

// A block naming no tool the request offered, or none offered at all, or
// one cut off, stays the text it was.
func TestTextWrittenCallLeftAsText(t *testing.T) {
	block := `<tool_call>{"name":"rm_rf","arguments":{}}</tool_call>`
	text, calls, finish, _ := relayedChat(t, `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}],`+textCallTools+`}`,
		chunkOf("Like this: "+block), stopChunk)
	if text != "Like this: "+block || len(calls) != 0 || finish != "stop" {
		t.Fatalf("unknown tool: text %q calls %v finish %q", text, calls, finish)
	}
	block = `<tool_call>{"name":"bash","arguments":{"command":"ls"}}</tool_call>`
	text, calls, finish, _ = relayedChat(t, `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`,
		chunkOf(block), stopChunk)
	if text != block || len(calls) != 0 || finish != "stop" {
		t.Fatalf("no tools: text %q calls %v finish %q", text, calls, finish)
	}
	cut := `<tool_call>{"name":"bash","arguments":{"command":"l`
	text, calls, finish, _ = relayedChat(t, `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}],`+textCallTools+`}`,
		chunkOf(cut), chunkOf("s"), stopChunk)
	if text != cut+"s" || len(calls) != 0 || finish != "stop" {
		t.Fatalf("cut: text %q calls %v finish %q", text, calls, finish)
	}
	// text that only looks like a tag's start goes on whole
	text, _, _, _ = relayedChat(t, `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}],`+textCallTools+`}`,
		chunkOf("a <tool"), chunkOf("tip> b"), stopChunk)
	if text != "a <tooltip> b" {
		t.Fatalf("lookalike: %q", text)
	}
}

// A native call keeps everything as it came: the text is not read for
// calls once the model has made one itself.
func TestTextWrittenCallBesideNative(t *testing.T) {
	text, calls, finish, _ := relayedChat(t, `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}],`+textCallTools+`}`,
		chunkOf(`<tool_call>{"name":"bash","arguments":{"command":"ls"}}`),
		`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_9","type":"function","function":{"name":"edit","arguments":"{}"}}]},"finish_reason":null}]}`,
		`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`)
	if text != `<tool_call>{"name":"bash","arguments":{"command":"ls"}}` || len(calls) != 1 || calls["edit"] != "{}" || finish != "tool_calls" {
		t.Fatalf("text %q calls %v finish %q", text, calls, finish)
	}
}
