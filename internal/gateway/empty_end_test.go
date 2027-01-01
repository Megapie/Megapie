package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// emptyStop is #6712's stream, as aistudio2api (magpie-gemini-web) sent
// it when Google's every regeneration came back malformed: keepalive
// comments while it waited, its role chunk with an empty content, then
// finish_reason "stop" and usage that counted the prompt and no output.
var emptyStop = sse(`: keepalive`,
	`data: {"id":"chatcmpl_1794688838638417321_17","object":"chat.completion.chunk","model":"gemini-4-hydrogen","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`,
	`: keepalive`,
	`data: {"id":"chatcmpl_1794688838638417321_17","object":"chat.completion.chunk","model":"gemini-4-hydrogen","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
	`data: {"id":"chatcmpl_1794688838638417321_17","object":"chat.completion.chunk","model":"gemini-4-hydrogen","choices":[],"usage":{"prompt_tokens":2048,"completion_tokens":0,"total_tokens":2048,"prompt_tokens_details":{"cached_tokens":61004}}}`,
	`data: [DONE]`)

var chatFromB = sse(`data: {"id":"c2","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant"}}]}`,
	`data: {"id":"c2","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"from b"}}]}`,
	`data: {"id":"c2","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`,
	`data: [DONE]`)

func orderedTestGroup(t testing.TB, model string, members ...string) {
	t.Helper()
	order, on := provider.Ordered, true
	if err := provider.ConfigureGroup(provider.AutoGroupID(model), members, &order, &on); err != nil {
		t.Fatal(err)
	}
}

// threeGroup saves auto/m of a, b and c, each a scripted Chat provider
// answering with its own replies.
func threeGroup(t *testing.T, a, b, c *scripted) {
	t.Helper()
	scriptedOn(t, "a", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	scriptedOn(t, "c", provider.Chat, c)
	orderedTestGroup(t, "m", "a/m", "b/m", "c/m")
}

func TestEmptyStopPreservedAcrossProtocols(t *testing.T) {
	for _, x := range []struct {
		name, path, body string
	}{
		{"chat", "/v1/chat/completions", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{"messages", "/v1/messages", `{"model":"auto/m","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{"responses", "/v1/responses", `{"model":"auto/m","stream":true,"input":"hi"}`},
		{"gemini", "/v1beta/models/auto/m:streamGenerateContent?alt=sse", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	} {
		t.Run(x.name, func(t *testing.T) {
			fresh(t)
			a := &scripted{replies: []reply{{200, "text/event-stream", emptyStop}}}
			b := &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}
			c := &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}
			threeGroup(t, a, b, c)
			s := New()
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", x.path, strings.NewReader(x.body)))
			code, body := rec.Code, rec.Body.String()
			end := map[string]string{"chat": `"finish_reason":"stop"`, "messages": "event: message_stop", "responses": "event: response.completed", "gemini": `"finishReason":"STOP"`}
			if code != 200 || strings.Contains(body, "from b") || strings.Count(body, end[x.name]) != 1 {
				t.Fatalf("%d %s %+v", code, body, lastRoute(s))
			}
			if a.n != 1 || b.n != 0 || c.n != 0 {
				t.Fatalf("a asked %d, b asked %d, c asked %d", a.n, b.n, c.n)
			}
			r := lastRoute(s)
			if len(r.Tries) != 1 || r.Tries[0].Rest != nil {
				t.Fatalf("tries: %+v", r.Tries)
			}
		})
	}
}

func TestEmptyWholeReplyPreserved(t *testing.T) {
	fresh(t)
	empty := `{"id":"x","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"stop"}],"usage":{"prompt_tokens":2048,"completion_tokens":0,"total_tokens":2048}}`
	a := &scripted{replies: []reply{{200, "", empty}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	c := &scripted{replies: []reply{{200, "", chatOK}}}
	threeGroup(t, a, b, c)
	s := New()
	code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, `"content":""`) || !strings.Contains(body, `"finish_reason":"stop"`) || a.n != 1 || b.n != 0 || c.n != 0 {
		t.Fatalf("%d %s (a %d, b %d, c %d)", code, body, a.n, b.n, c.n)
	}
	r := lastRoute(s)
	if len(r.Tries) != 1 || r.Tries[0].Rest != nil {
		t.Fatalf("tries: %+v", r.Tries)
	}
}

func TestEmptyStopEndsWithTheFirstMember(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{200, "text/event-stream", emptyStop}}}
	b := &scripted{replies: []reply{{200, "text/event-stream", emptyStop}}}
	c := &scripted{replies: []reply{{200, "text/event-stream", emptyStop}}}
	threeGroup(t, a, b, c)
	s := New()
	code, body := postAs(t, s, "", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, `"finish_reason":"stop"`) || strings.Contains(body, emptyReply) {
		t.Fatalf("%d %s", code, body)
	}
	if a.n != 1 || b.n != 0 || c.n != 0 {
		t.Fatalf("a asked %d, b asked %d, c asked %d", a.n, b.n, c.n)
	}

	fresh(t)
	a = &scripted{replies: []reply{{200, "text/event-stream", emptyStop}}}
	scriptedOn(t, "a", provider.Chat, a)
	code, body = postAs(t, New(), "", `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, `"finish_reason":"stop"`) || a.n != 1 {
		t.Fatalf("alone: %d %s (asked %d)", code, body, a.n)
	}
}

// longcatThought is #7446's turn as catpaw/longcat-2.5 sent it through a
// routing group (paom-x): its role chunk, reasoning whose last line says
// a tool call is next — paom-x's own three lines — then finish_reason
// "stop" with no text and no call, and usage that counted the reasoning.
// The chunks are as ggbdpq wrote them down from it.
var longcatThought = sse(
	`data: {"choices":[{"index":0,"delta":{"content":"","role":"assistant"}}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
	`data: {"choices":[{"index":0,"delta":{"reasoning_content":"Let me output tool calls. Let me start with reads."}}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
	`data: {"choices":[{"index":0,"delta":{"reasoning_content":"Let me read core.py's APP_VERSION line quickly via grep."}}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
	`data: {"choices":[{"index":0,"delta":{"reasoning_content":"让我做。"}}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
	`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
	`data: {"choices":[],"created":1763600000,"id":"c1","usage":{"completion_tokens":811,"prompt_tokens":50000,"total_tokens":50811},"model":"longcat-2.5"}`,
	`data: [DONE]`)

// longcatThoughtStopped is the same turn with its last reasoning and its
// stop in one chunk, as a relay that folds them together sends it.
var longcatThoughtStopped = sse(
	`data: {"choices":[{"index":0,"delta":{"content":"","role":"assistant"}}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
	`data: {"choices":[{"index":0,"delta":{"reasoning_content":"Let me output tool calls. Let me start with reads."}}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
	`data: {"choices":[{"index":0,"delta":{"reasoning_content":"让我做。"},"finish_reason":"stop"}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
	`data: {"choices":[],"created":1763600000,"id":"c1","usage":{"completion_tokens":811,"prompt_tokens":50000,"total_tokens":50811},"model":"longcat-2.5"}`,
	`data: [DONE]`)

// thoughtGroup is threeGroup with each member serving model.
func thoughtGroup(t *testing.T, model string, a, b, c *scripted) {
	t.Helper()
	for id, s := range map[string]*scripted{"a": a, "b": b, "c": c} {
		up := httptest.NewServer(s)
		t.Cleanup(up.Close)
		if err := provider.Save(provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k", Models: []string{model}, Chat: up.URL + "/v1"}); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, model, "a/"+model, "b/"+model, "c/"+model)
}

func TestReasonedThenStoppedDoesNotChangeMembers(t *testing.T) {
	for _, x := range []struct {
		name, model, reply, path, body string
		shown                          int // 1 shown, 0 not, -1 either
	}{
		{"chat", "m", longcatThought, "/v1/chat/completions", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`, -1},
		{"chat/one-chunk", "m", longcatThoughtStopped, "/v1/chat/completions", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`, -1},
		{"messages", "m", longcatThought, "/v1/messages", `{"model":"auto/m","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, 1},
		{"messages/one-chunk", "m", longcatThoughtStopped, "/v1/messages", `{"model":"auto/m","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, 1},
		{"responses", "m", longcatThought, "/v1/responses", `{"model":"auto/m","stream":true,"input":"hi"}`, 1},
		{"chat/held", "deepseek-v4.1-flash", longcatThought, "/v1/chat/completions", `{"model":"auto/deepseek-v4.1-flash","stream":true,"messages":[{"role":"user","content":"hi"}]}`, -1},
		{"messages/held", "deepseek-v4.1-flash", longcatThought, "/v1/messages", `{"model":"auto/deepseek-v4.1-flash","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, 1},
		{"chat/uncounted", "m", longcatThoughtUncounted, "/v1/chat/completions", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`, -1},
		{"messages/uncounted", "m", longcatThoughtUncounted, "/v1/messages", `{"model":"auto/m","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, 1},
		{"responses/uncounted", "m", longcatThoughtUncounted, "/v1/responses", `{"model":"auto/m","stream":true,"input":"hi"}`, 1},
		{"chat/held/uncounted", "deepseek-v4.1-flash", longcatThoughtUncounted, "/v1/chat/completions", `{"model":"auto/deepseek-v4.1-flash","stream":true,"messages":[{"role":"user","content":"hi"}]}`, -1},
		{"messages/held/uncounted", "deepseek-v4.1-flash", longcatThoughtUncounted, "/v1/messages", `{"model":"auto/deepseek-v4.1-flash","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, 1},
	} {
		t.Run(x.name, func(t *testing.T) {
			fresh(t)
			a := &scripted{replies: []reply{{200, "text/event-stream", x.reply}}}
			b := &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}
			c := &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}
			thoughtGroup(t, x.model, a, b, c)
			s := New()
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", x.path, strings.NewReader(x.body)))
			code, body := rec.Code, rec.Body.String()
			shown := strings.Contains(body, "让我做")
			counted := x.reply != longcatThoughtUncounted
			if code != 200 || strings.Contains(body, "from b") || strings.Contains(body, emptyReply) != counted ||
				x.shown == 1 && !shown || x.shown == 0 && shown {
				t.Fatalf("%d %s %+v", code, body, lastRoute(s))
			}
			for _, end := range []string{`"finish_reason":"stop"`, `data: [DONE]`, `"stop_reason":"end_turn"`, `event: message_stop`, `event: response.completed`} {
				if n := strings.Count(body, end); n > 1 {
					t.Fatalf("%s %d times: %s", end, n, body)
				}
			}
			if counted && !strings.Contains(body, "811") {
				t.Errorf("missing token count: %s", body)
			}
			if a.n != 1 || b.n != 0 || c.n != 0 {
				t.Fatalf("a asked %d, b asked %d, c asked %d", a.n, b.n, c.n)
			}
			r := lastRoute(s)
			if len(r.Tries) != 1 || r.Tries[0].Rest != nil {
				t.Fatalf("tries: %+v", r.Tries)
			}
		})
	}
}

func TestReasonedEndKeepsEachUpstreamsReply(t *testing.T) {
	for _, x := range []struct {
		name  string
		proto provider.Protocol
		body  string
	}{
		{"messages", provider.Anthropic, sse(
			"event: message_start\ndata: "+`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"usage":{"input_tokens":50000,"output_tokens":0}}}`,
			"event: content_block_start\ndata: "+`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
			"event: content_block_delta\ndata: "+`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Let me read core.py's APP_VERSION line quickly via grep."}}`,
			"event: content_block_delta\ndata: "+`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`,
			"event: content_block_stop\ndata: "+`{"type":"content_block_stop","index":0}`,
			"event: message_delta\ndata: "+`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":279}}`,
			"event: message_stop\ndata: "+`{"type":"message_stop"}`)},
		{"responses", provider.Responses, sse(
			"event: response.created\ndata: "+`{"type":"response.created","response":{"id":"r","status":"in_progress","output":[]}}`,
			"event: response.output_item.added\ndata: "+`{"type":"response.output_item.added","output_index":0,"item":{"id":"rs","type":"reasoning","summary":[]}}`,
			"event: response.reasoning_summary_text.delta\ndata: "+`{"type":"response.reasoning_summary_text.delta","item_id":"rs","output_index":0,"summary_index":0,"delta":"让我做。"}`,
			"event: response.output_item.done\ndata: "+`{"type":"response.output_item.done","output_index":0,"item":{"id":"rs","type":"reasoning","summary":[{"type":"summary_text","text":"让我做。"}]}}`,
			"event: response.completed\ndata: "+`{"type":"response.completed","response":{"id":"r","status":"completed","output":[{"id":"rs","type":"reasoning","summary":[{"type":"summary_text","text":"让我做。"}]}],"usage":{"input_tokens":50000,"output_tokens":401,"total_tokens":50401}}}`)},
	} {
		t.Run(x.name, func(t *testing.T) {
			fresh(t)
			a := &scripted{replies: []reply{{200, "text/event-stream", x.body}}}
			b := &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}
			scriptedOn(t, "a", x.proto, a)
			scriptedOn(t, "b", provider.Chat, b)
			orderedTestGroup(t, "m", "a/m", "b/m")
			s := New()
			code, body := postAs(t, s, "", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
			if code != 200 || strings.Contains(body, "from b") || a.n != 1 || b.n != 0 || strings.Count(body, `"finish_reason":"stop"`) != 1 || chatThinkOf(body) == "" {
				t.Fatalf("%d %s (a %d, b %d) %+v", code, body, a.n, b.n, lastRoute(s).Tries)
			}
			if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Rest != nil {
				t.Fatalf("tries: %+v", r.Tries)
			}
		})
	}
}

func TestReasonedWholeReplyReturnsEmptyReplyError(t *testing.T) {
	thought := `{"id":"c1","object":"chat.completion","created":1763600000,"model":"longcat-2.5","choices":[{"index":0,"message":{"role":"assistant","content":"","reasoning_content":"Let me output tool calls. Let me start with reads."},"finish_reason":"stop"}],"usage":{"prompt_tokens":50000,"completion_tokens":811,"total_tokens":50811}}`
	for _, x := range []struct{ path, body string }{
		{"/v1/chat/completions", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/messages", `{"model":"auto/m","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/responses", `{"model":"auto/m","input":"hi"}`},
	} {
		t.Run(x.path, func(t *testing.T) {
			fresh(t)
			a := &scripted{replies: []reply{{200, "", thought}}}
			b := &scripted{replies: []reply{{200, "", chatOK}}}
			c := &scripted{replies: []reply{{200, "", chatOK}}}
			threeGroup(t, a, b, c)
			s := New()
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", x.path, strings.NewReader(x.body)))
			code, body := rec.Code, rec.Body.String()
			if code != 502 || !strings.Contains(body, emptyReply) || !strings.Contains(body, "811") || strings.Contains(body, "hello") || a.n != 1 || b.n != 0 || c.n != 0 {
				t.Fatalf("%d %s (a %d, b %d, c %d)", code, body, a.n, b.n, c.n)
			}
			r := lastRoute(s)
			if len(r.Tries) != 1 || r.Tries[0].Rest != nil || !strings.Contains(r.Tries[0].Error, emptyReply) {
				t.Fatalf("tries: %+v", r.Tries)
			}
		})
	}
}

// longcatThoughtUncounted is longcatThought with no usage frame.
var longcatThoughtUncounted = sse(
	`data: {"choices":[{"index":0,"delta":{"content":"","role":"assistant"}}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
	`data: {"choices":[{"index":0,"delta":{"reasoning_content":"让我做。"}}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
	`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
	`data: [DONE]`)

func TestReasonedThenStoppedEndsAtTheFirstMember(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{200, "text/event-stream", longcatThoughtUncounted}}}
	b := &scripted{replies: []reply{{200, "text/event-stream", longcatThoughtUncounted}}}
	c := &scripted{replies: []reply{{200, "text/event-stream", longcatThoughtUncounted}}}
	threeGroup(t, a, b, c)
	code, body := postAs(t, New(), "", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || strings.Count(body, `"finish_reason":"stop"`) != 1 || !strings.Contains(body, "让我做") || strings.Contains(body, emptyReply) {
		t.Fatalf("%d %s", code, body)
	}
	if a.n != 1 || b.n != 0 || c.n != 0 {
		t.Fatalf("a asked %d, b asked %d, c asked %d", a.n, b.n, c.n)
	}

	fresh(t)
	a = &scripted{replies: []reply{{200, "text/event-stream", longcatThought}}}
	b = &scripted{replies: []reply{{200, "text/event-stream", longcatThought}}}
	c = &scripted{replies: []reply{{200, "text/event-stream", longcatThought}}}
	threeGroup(t, a, b, c)
	code, body = postAs(t, New(), "", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, "A: "+emptyReply) || strings.Contains(body, `"finish_reason":"stop"`) {
		t.Fatalf("counted: %d %s", code, body)
	}
	if a.n != 1 || b.n != 0 || c.n != 0 {
		t.Fatalf("counted: a asked %d, b asked %d, c asked %d", a.n, b.n, c.n)
	}

	fresh(t)
	a = &scripted{replies: []reply{{200, "text/event-stream", longcatThoughtUncounted}}}
	scriptedOn(t, "a", provider.Chat, a)
	code, body = postAs(t, New(), "", `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, `"finish_reason":"stop"`) || !strings.Contains(body, "让我做") || a.n != 1 {
		t.Fatalf("alone: %d %s (asked %d)", code, body, a.n)
	}

	fresh(t)
	answered := sse(
		`data: {"choices":[{"index":0,"delta":{"content":"","role":"assistant"}}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
		`data: {"choices":[{"index":0,"delta":{"reasoning_content":"让我做。"}}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
		`data: {"choices":[{"index":0,"delta":{"content":"done from a"}}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"created":1763600000,"id":"c1","model":"longcat-2.5"}`,
		`data: [DONE]`)
	a = &scripted{replies: []reply{{200, "text/event-stream", answered}}}
	b = &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}
	c = &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}
	threeGroup(t, a, b, c)
	code, body = postAs(t, New(), "", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, "done from a") || !strings.Contains(body, "让我做") || b.n != 0 {
		t.Fatalf("answered: %d %s (b asked %d)", code, body, b.n)
	}
}

// streamEvent tells a reply's end with nothing in its event apart, in
// each protocol, from one that ends a reply with something in it or for
// a reason of its own.
func TestStreamEventEmptyEnd(t *testing.T) {
	for _, x := range []struct {
		ev   string
		kind int
	}{
		{`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, eventEmptyEnd},
		{`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":"stop"}]}`, eventEmptyEnd},
		{`data: {"choices":[{"index":0,"delta":{"content":"hi"},"finish_reason":"stop"}]}`, eventContent},
		{`data: {"choices":[{"index":0,"delta":{"reasoning_content":"hm"},"finish_reason":"stop"}]}`, eventEmptyEnd},
		{`data: {"choices":[{"index":0,"delta":{"reasoning_content":"hm"},"finish_reason":"length"}]}`, eventContent},
		{`data: {"choices":[{"index":0,"delta":{"reasoning_content":"hm"}}]}`, eventThinking},
		{`data: {"choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`, eventContent},
		{`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`, eventEmptyEnd},
		{`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`, eventContent},
		{`event: response.completed` + "\n" + `data: {"type":"response.completed","response":{"status":"completed","output":[],"usage":{"input_tokens":5,"output_tokens":0}}}`, eventEmptyEnd},
		{`event: response.completed` + "\n" + `data: {"type":"response.completed","response":{"status":"incomplete","output":[]}}`, eventContent},
		{`data: {"candidates":[{"content":{"role":"model","parts":[{"text":""}]},"finishReason":"STOP"}]}`, eventEmptyEnd},
		{`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":"STOP"}]}`, eventContent},
		{`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"hm","thought":true}]},"finishReason":"STOP"}]}`, eventEmptyEnd},
		{`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"hm","thought":true},{"text":"hi"}]},"finishReason":"STOP"}]}`, eventContent},
		{`data: {"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"MAX_TOKENS"}]}`, eventContent},
	} {
		if k, _, _ := streamEvent([]byte(x.ev)); k != x.kind {
			t.Errorf("streamEvent(%s) = %d, want %d", x.ev, k, x.kind)
		}
	}
}

func TestEmptyEndStaysWithEachUpstream(t *testing.T) {
	for _, x := range []struct {
		name  string
		proto provider.Protocol
		body  string
	}{
		{"messages", provider.Anthropic, sse(
			"event: message_start\ndata: "+`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"usage":{"input_tokens":2048,"output_tokens":0}}}`,
			"event: ping\ndata: "+`{"type":"ping"}`,
			"event: message_delta\ndata: "+`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":0}}`,
			"event: message_stop\ndata: "+`{"type":"message_stop"}`)},
		{"responses", provider.Responses, sse(
			"event: response.created\ndata: "+`{"type":"response.created","response":{"id":"r","status":"in_progress","output":[]}}`,
			"event: response.completed\ndata: "+`{"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":2048,"output_tokens":0,"total_tokens":2048}}}`)},
	} {
		t.Run(x.name, func(t *testing.T) {
			fresh(t)
			a := &scripted{replies: []reply{{200, "text/event-stream", x.body}}}
			b := &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}
			scriptedOn(t, "a", x.proto, a)
			scriptedOn(t, "b", provider.Chat, b)
			orderedTestGroup(t, "m", "a/m", "b/m")
			s := New()
			code, body := postAs(t, s, "", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
			if code != 200 || strings.Contains(body, "from b") || a.n != 1 || b.n != 0 || strings.Count(body, `"finish_reason":"stop"`) != 1 {
				t.Fatalf("%d %s (a %d, b %d) %+v", code, body, a.n, b.n, lastRoute(s).Tries)
			}
			if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Rest != nil {
				t.Fatalf("tries: %+v", r.Tries)
			}
		})
	}
}
