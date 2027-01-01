package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Claude refusing after it has only thought, as Opus did Claude Code
// through a group (#248): thinking streamed, then stop_reason "refusal"
// with no word of the reply said. 381–707 tokens out, 200 on the routing
// page, and Claude Code's "…'s safeguards stopped the response above".
var anthropicThoughtThenRefused = sse(`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"m1","role":"assistant","model":"m","content":[],"usage":{"input_tokens":2,"cache_read_input_tokens":32749}}}`,
	`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
	`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"The user wants a plan for"}}`,
	`event: ping`+"\n"+`data: {"type":"ping"}`,
	`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":" the next step."}}`,
	`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`,
	`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`,
	`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"refusal","stop_sequence":null},"usage":{"output_tokens":381}}`,
	`event: message_stop`+"\n"+`data: {"type":"message_stop"}`)

var anthropicThoughtThenAnswered = sse(`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"m1","role":"assistant","model":"m","content":[]}}`,
	`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
	`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hm"}}`,
	`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`,
	`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
	`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"from a"}}`,
	`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":1}`,
	`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4}}`,
	`event: message_stop`+"\n"+`data: {"type":"message_stop"}`)

const claudeCodeAsk = `{"model":"group/g","max_tokens":10,"stream":true,"thinking":{"type":"adaptive"},"messages":[{"role":"user","content":"hi"}]}`

func TestRefusalAfterThinkingGoesToClient(t *testing.T) {
	chatThought := sse(`data: {"id":"c1","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"thinking it over"}}]}`,
		`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"content_filter"}]}`,
		`data: [DONE]`)
	responsesThought := sse(`event: response.created`+"\n"+`data: {"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}`,
		`event: response.output_item.added`+"\n"+`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"rs_1","type":"reasoning","summary":[]}}`,
		`event: response.reasoning_summary_part.added`+"\n"+`data: {"type":"response.reasoning_summary_part.added","item_id":"rs_1","output_index":0,"summary_index":0,"part":{"type":"summary_text","text":""}}`,
		`event: response.reasoning_summary_text.delta`+"\n"+`data: {"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"summary_index":0,"delta":"**Planning the step**"}`,
		`event: response.reasoning_summary_text.done`+"\n"+`data: {"type":"response.reasoning_summary_text.done","item_id":"rs_1","output_index":0,"summary_index":0,"text":"**Planning the step**"}`,
		`event: response.output_item.done`+"\n"+`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"rs_1","type":"reasoning","summary":[{"type":"summary_text","text":"**Planning the step**"}]}}`,
		`event: response.failed`+"\n"+`data: {"type":"response.failed","response":{"id":"resp_1","status":"failed","error":{"code":"bio_policy","message":"This content was flagged for possible biological risk."}}}`)
	for _, x := range []struct {
		name  string
		setup func(t *testing.T, s *scripted)
		reply string
		path  string
		ask   string
		model string // a model whose vendor refuses after thinking
	}{
		{"claude to claude code", func(t *testing.T, s *scripted) { scriptedOn(t, "a", provider.Anthropic, s) }, anthropicThoughtThenRefused, "/v1/messages", claudeCodeAsk, "claude-opus-5-5"},
		{"claude to codex", func(t *testing.T, s *scripted) { scriptedOn(t, "a", provider.Anthropic, s) }, anthropicThoughtThenRefused, "/v1/responses", codexAsk, "claude-opus-5-5"},
		{"chat to claude code", func(t *testing.T, s *scripted) { scriptedOn(t, "a", provider.Chat, s) }, chatThought, "/v1/messages", claudeCodeAsk, "gpt-5.2"},
		{"responses to codex", func(t *testing.T, s *scripted) { responsesOn(t, "a", s) }, responsesThought, "/v1/responses", codexAsk, "gpt-5.2"},
		{"responses to claude code", func(t *testing.T, s *scripted) { responsesOn(t, "a", s) }, responsesThought, "/v1/messages", claudeCodeAsk, "gpt-5.2"},
	} {
		t.Run(x.name, func(t *testing.T) {
			fresh(t)
			a := &scripted{replies: []reply{{200, "text/event-stream", x.reply}}}
			b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
			x.setup(t, a)
			pa, err := provider.Find("a")
			if err != nil {
				t.Fatal(err)
			}
			pa.Models = []string{x.model}
			if err := provider.Save(*pa); err != nil {
				t.Fatal(err)
			}
			scriptedOn(t, "b", provider.Anthropic, b)
			change(t, "b", func(p *provider.Provider) { p.Models = []string{x.model} })
			orderedTestGroup(t, x.model, "a/"+x.model, "b/"+x.model)
			s := New()
			code, body := sendTo(s, x.path, strings.Replace(x.ask, "group/g", "auto/"+x.model, 1))
			if code != 200 || a.n != 1 || b.n != 0 || strings.Contains(body, "from b") || (!strings.Contains(body, "refusal") && !strings.Contains(body, "filter") && !strings.Contains(body, "bio_policy")) {
				t.Fatalf("%d %s (a %d b %d)", code, body, a.n, b.n)
			}
			r := lastRoute(s)
			wantStatus := 200
			if x.reply == responsesThought && x.path == "/v1/messages" {
				wantStatus = 400
			}
			if len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Rest != nil || r.Status != wantStatus || r.Tries[0].Status != wantStatus {
				t.Fatalf("tries: %+v", r.Tries)
			}
		})
	}

	// thinking that goes on to an answer comes through whole, as it came
	fresh(t)
	a := &scripted{replies: []reply{{200, "text/event-stream", anthropicThoughtThenAnswered}}}
	b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
	scriptedOn(t, "a", provider.Anthropic, a)
	scriptedOn(t, "b", provider.Anthropic, b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	if code, body := sendTo(New(), "/v1/messages", strings.Replace(claudeCodeAsk, "group/g", "auto/m", 1)); code != 200 || body != namedAs(anthropicThoughtThenAnswered, "auto/m") || b.n != 0 {
		t.Fatalf("answered: %d %s (b %d)", code, body, b.n)
	}
}

func TestDeepSeekRefusalAfterThinkingGoesToClient(t *testing.T) {
	refused := sse(`data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":""},"finish_reason":null}]}`,
		`data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"reasoning_content":"The user is asking"},"finish_reason":null}]}`,
		`data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"reasoning_content":" about it."},"finish_reason":null}]}`,
		`data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"content_filter"}],"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`,
		`data: [DONE]`)
	answered := sse(`data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"The user is asking"},"finish_reason":null}]}`,
		`data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{"content":"from a"},"finish_reason":null}]}`,
		`data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4.1-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}`,
		`data: [DONE]`)
	run := func(t *testing.T, up string) (*scripted, *scripted, *Server, int, string) {
		fresh(t)
		a := &scripted{replies: []reply{{200, "text/event-stream", up}}}
		b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
		scriptedOn(t, "a", provider.Chat, a)
		pa, err := provider.Find("a")
		if err != nil {
			t.Fatal(err)
		}
		pa.Models = []string{"deepseek-v4.1-flash"}
		if err := provider.Save(*pa); err != nil {
			t.Fatal(err)
		}
		scriptedOn(t, "b", provider.Anthropic, b)
		change(t, "b", func(p *provider.Provider) { p.Models = pa.Models })
		orderedTestGroup(t, pa.Models[0], "a/deepseek-v4.1-flash", "b/deepseek-v4.1-flash")
		s := New()
		code, body := sendTo(s, "/v1/messages", strings.Replace(claudeCodeAsk, "group/g", "auto/deepseek-v4.1-flash", 1))
		return a, b, s, code, body
	}
	t.Run("refused", func(t *testing.T) {
		a, b, s, code, body := run(t, refused)
		if code != 200 || strings.Contains(body, "from b") || !strings.Contains(body, "refusal") || a.n != 1 || b.n != 0 {
			t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.n)
		}
		r := lastRoute(s)
		if len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Rest != nil || r.Status != 200 {
			t.Fatalf("tries: %+v", r.Tries)
		}
	})
	// What workbuddy 0.2.5 hands on from itspig's literal WorkBuddy chunks
	// (plugins #540): the reasoning chunk with an empty content and refusal,
	// and the content_filter chunk with "\nSorry, I can't respond to this
	// question.\n" taken out, its null and empty fields kept.
	workbuddy := sse(`data: {"choices":[{"delta":{"content":"","extra_fields":null,"function_call":null,"reasoning_content":" node","refusal":""},"finish_reason":null,"index":0,"logprobs":null}],"created":1793401068,"id":"c56c77084382622efa17c799396db5cf","model":"deepseek-v4.1-flash","object":"chat.completion.chunk","usage":null}`,
		`data: {"choices":[{"delta":{"extra_fields":null,"function_call":null,"refusal":"","role":"assistant"},"finish_reason":"content_filter","index":0,"logprobs":null}],"created":0,"id":"c56c77084382622efa17c799396db5cf","model":"deepseek-v4.1-flash","object":"chat.completion.chunk","usage":null}`,
		`data: [DONE]`)
	t.Run("workbuddy's own chunks", func(t *testing.T) {
		a, b, s, code, body := run(t, workbuddy)
		if code != 200 || strings.Contains(body, "from b") || !strings.Contains(body, "refusal") || a.n != 1 || b.n != 0 {
			t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.n)
		}
		r := lastRoute(s)
		if len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Rest != nil || r.Status != 200 {
			t.Fatalf("tries: %+v", r.Tries)
		}
	})
	// The same from WorkBuddy's own framing, as workbuddy 0.2.6 hands it
	// on: "tool_calls": [] and "finish_reason": "" on every delta, an empty
	// reasoning_content beside the line it took out (plugins #540).
	wire := sse(`data: {"choices":[{"delta":{"content":"","extra_fields":null,"function_call":null,"reasoning_content":" node","refusal":"","tool_calls":[]},"finish_reason":"","index":0,"logprobs":null}],"created":1793401068,"id":"c56c77084382622efa17c799396db5cf","model":"deepseek-v4.1-flash","object":"chat.completion.chunk","usage":null}`,
		`data: {"choices":[{"delta":{"extra_fields":null,"function_call":null,"reasoning_content":"","refusal":"","role":"assistant","tool_calls":[]},"finish_reason":"content_filter","index":0,"logprobs":null}],"created":0,"id":"c56c77084382622efa17c799396db5cf","model":"deepseek-v4.1-flash","object":"chat.completion.chunk","usage":null}`,
		`data: [DONE]`)
	t.Run("workbuddy's wire", func(t *testing.T) {
		a, b, s, code, body := run(t, wire)
		if code != 200 || strings.Contains(body, "from b") || !strings.Contains(body, "refusal") || a.n != 1 || b.n != 0 {
			t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.n)
		}
		if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Fail != failRefused {
			t.Fatalf("tries: %+v", r.Tries)
		}
	})
	t.Run("answered", func(t *testing.T) {
		a, b, _, code, body := run(t, answered)
		if code != 200 || !strings.Contains(body, "The user is asking") || !strings.Contains(body, "from a") || strings.Contains(body, "from b") || a.n != 1 || b.n != 0 {
			t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.n)
		}
	})
}
