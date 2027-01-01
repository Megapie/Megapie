package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// cutChat is a Chat upstream that severs the reply mid-stream on the calls
// cut names: the events given go out with a Content-Length promising more,
// then the connection closes. Other calls answer whole. Bodies journals
// what each call was asked.
type cutChat struct {
	mu     sync.Mutex
	bodies []map[string]any
	paths  []string
	cuts   map[int][]string
	whole  []string
}

func (f *cutChat) serve(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	var body map[string]any
	b, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(b, &body); err != nil {
		t.Errorf("upstream request isn't JSON: %s", b)
	}
	f.mu.Lock()
	call := len(f.bodies)
	f.bodies = append(f.bodies, body)
	f.paths = append(f.paths, r.URL.Path)
	events, cut := f.cuts[call]
	whole := f.whole
	f.mu.Unlock()
	if !cut {
		events = whole
	}
	writeStream(w, events, cut, "data: [DONE]\n\n")
}

// writeStream writes events as an SSE stream, ending with tail; when cut,
// it severs the connection after them with a Content-Length promising
// more, the way an upstream dying mid-reply leaves the stream.
func writeStream(w http.ResponseWriter, events []string, cut bool, tail string) {
	w.Header().Set("Content-Type", "text/event-stream")
	if !cut {
		for _, ev := range events {
			io.WriteString(w, "data: "+ev+"\n\n")
		}
		io.WriteString(w, tail)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		panic("no hijacker")
	}
	conn, buf, err := hj.Hijack()
	if err != nil {
		panic(err)
	}
	defer conn.Close()
	var sb strings.Builder
	for _, ev := range events {
		sb.WriteString("data: " + ev + "\n\n")
	}
	fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nContent-Length: %d\r\n\r\n", sb.Len()+100)
	io.WriteString(buf, sb.String())
	buf.Flush()
}

func (f *cutChat) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bodies)
}

// path is the path call was asked on.
func (f *cutChat) path(call int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.paths[call]
}

// cutAnthropic is an Anthropic upstream that severs the reply mid-stream
// on the calls cut names, as cutChat does for a Chat one; fails calls it
// answers with the status's error body instead. Bodies journals what each
// call was asked.
type cutAnthropic struct {
	mu     sync.Mutex
	bodies []map[string]any
	cuts   map[int][]string
	whole  []string
	fails  map[int]string
}

func (f *cutAnthropic) serve(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	var body map[string]any
	b, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(b, &body); err != nil {
		t.Errorf("upstream request isn't JSON: %s", b)
	}
	f.mu.Lock()
	call := len(f.bodies)
	f.bodies = append(f.bodies, body)
	events, cut := f.cuts[call]
	whole, fails := f.whole, f.fails[call]
	f.mu.Unlock()
	if fails != "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, fails)
		return
	}
	if !cut {
		events = whole
	}
	writeStream(w, events, cut, "")
}

func (f *cutAnthropic) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bodies)
}

func anthStart(model string, input int) string {
	return fmt.Sprintf(`{"type":"message_start","message":{"id":"m1","type":"message","role":"assistant","model":%q,"content":[],"usage":{"input_tokens":%d,"output_tokens":0}}}`, model, input)
}

func anthThink(s string) string {
	return `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":` + jsonStr(s) + `}}`
}

func anthText(s string) string {
	return `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":` + jsonStr(s) + `}}`
}

func anthStop(output int) string {
	return fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":%d}}`, output)
}

// continuationChatServer points a provider whose only API is Anthropic's
// at f, and answers a Chat request for its model: the reply is translated.
func continuationChatServer(t *testing.T, model string, f *cutAnthropic) string {
	t.Helper()
	fresh(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f.serve(t, w, r) }))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "up", Name: "UP", Key: "k", Models: []string{model}, Anthropic: up.URL}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return chatClientRequest(t, model)
}
func chatClientRequest(t *testing.T, model string) string {
	t.Helper()
	code, body := post(t, "/v1/chat/completions", `{"model":"up/`+model+`","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 {
		t.Fatalf("status %d: %s", code, body)
	}
	return body
}

// chatTextOf concatenates a Chat stream's content deltas, chatThinkOf its
// reasoning deltas; chatUsageOf is the usage of its last chunk that
// carries one.
func chatTextOf(body string) string {
	return chatDeltaOf(body, "content")
}

func chatThinkOf(body string) string {
	return chatDeltaOf(body, "reasoning_content")
}

func chatDeltaOf(body, field string) string {
	var sb strings.Builder
	for _, ev := range events(body) {
		for _, c := range choices(ev) {
			if d, ok := c["delta"].(map[string]any); ok {
				if s, _ := d[field].(string); s != "" {
					sb.WriteString(s)
				}
			}
		}
	}
	return sb.String()
}

func chatUsageOf(body string) map[string]any {
	var out map[string]any
	for _, ev := range events(body) {
		if u, ok := ev["usage"].(map[string]any); ok {
			out = u
		}
	}
	return out
}

func choices(ev map[string]any) []map[string]any {
	var out []map[string]any
	cs, _ := ev["choices"].([]any)
	for _, c := range cs {
		if m, ok := c.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// chatThink and chatText are one Chat chunk of reasoning and of text.
func chatThink(model, s string) string {
	return fmt.Sprintf(`{"id":"c1","model":%q,"choices":[{"index":0,"delta":{"reasoning_content":%s}}]}`, model, jsonStr(s))
}

func chatText(model, s string) string {
	return fmt.Sprintf(`{"id":"c1","model":%q,"choices":[{"index":0,"delta":{"content":%s}}]}`, model, jsonStr(s))
}

func chatStop(model string) string {
	return fmt.Sprintf(`{"id":"c1","model":%q,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":4}}`, model)
}

// continuationServer points a provider whose only API is Chat at f, and
// answers a Messages request for its model: the reply is translated.
func continuationServer(t *testing.T, model string, f *cutChat) string {
	t.Helper()
	fresh(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f.serve(t, w, r) }))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "up", Name: "UP", Key: "k", Models: []string{model}, Chat: up.URL + "/v1"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	code, body := post(t, "/v1/messages", `{"model":"up/`+model+`","max_tokens":32000,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 {
		t.Fatalf("status %d: %s", code, body)
	}
	return body
}

// textOf concatenates a Messages stream's text deltas, thinkOf its
// thinking deltas.
func textOf(body string) string {
	var sb strings.Builder
	for _, ev := range events(body) {
		if ev["type"] == "content_block_delta" {
			if d, ok := ev["delta"].(map[string]any); ok && d["type"] == "text_delta" {
				sb.WriteString(d["text"].(string))
			}
		}
	}
	return sb.String()
}

func thinkOf(body string) string {
	var sb strings.Builder
	for _, ev := range events(body) {
		if ev["type"] == "content_block_delta" {
			if d, ok := ev["delta"].(map[string]any); ok && d["type"] == "thinking_delta" {
				sb.WriteString(d["thinking"].(string))
			}
		}
	}
	return sb.String()
}

func messageStops(body string) (starts, stops, errs int) {
	for _, ev := range events(body) {
		switch ev["type"] {
		case "message_start":
			starts++
		case "message_stop":
			stops++
		case "error":
			errs++
		}
	}
	return
}

func checkCutMessages(t *testing.T, calls int, body, text, thinking string) {
	t.Helper()
	starts, stops, errs := messageStops(body)
	if calls != 1 || starts != 1 || stops != 0 || errs != 1 || textOf(body) != text || thinkOf(body) != thinking {
		t.Fatalf("asked %d times: %s", calls, body)
	}
}
func checkCutChat(t *testing.T, calls int, body, text, thinking string) {
	t.Helper()
	if calls != 1 || chatTextOf(body) != text || chatThinkOf(body) != thinking || strings.Count(body, `"error":{`) != 1 || strings.Contains(body, `"tool_calls":[`) {
		t.Fatalf("asked %d times: %s", calls, body)
	}
}
func TestStreamCutMidReplyKeepsPartialText(t *testing.T) {
	f := &cutChat{
		cuts:  map[int][]string{0: {chatThink("kimi-k3", "think-1"), chatText("kimi-k3", "hel")}},
		whole: []string{chatThink("kimi-k3", "think-2"), chatText("kimi-k3", "lo"), chatStop("kimi-k3")},
	}
	body := continuationServer(t, "kimi-k3", f)
	checkCutMessages(t, f.calls(), body, "hel", "think-1")
}

func TestStreamCutNeverRepeatsPartialText(t *testing.T) {
	f := &cutChat{
		cuts:  map[int][]string{0: {chatText("kimi-k3", "hel")}},
		whole: []string{chatText("kimi-k3", "hel"), chatText("kimi-k3", "lo"), chatStop("kimi-k3")},
	}
	body := continuationServer(t, "kimi-k3", f)
	checkCutMessages(t, f.calls(), body, "hel", "")
}

func TestStreamCutAfterToolCallEndsAsBefore(t *testing.T) {
	f := &cutChat{
		cuts: map[int][]string{0: {
			chatText("kimi-k3", "hel"),
			`{"id":"c1","model":"kimi-k3","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"ci"}}]}}]}`,
		}},
	}
	body := continuationServer(t, "kimi-k3", f)
	if f.calls() != 1 {
		t.Fatalf("a reply with a tool call begun was asked again: %d calls", f.calls())
	}
	if _, _, errs := messageStops(body); errs != 1 {
		t.Fatalf("no error event in the stream: %s", body)
	}
	if !strings.Contains(body, "connection lost mid-reply") {
		t.Fatalf("the error doesn't say the connection was lost: %s", body)
	}
}

func TestStreamCutDoesNotUseARetryBudget(t *testing.T) {
	f := &cutChat{
		cuts: map[int][]string{0: {chatText("kimi-k3", "hel")}, 1: {chatText("kimi-k3", "hel")}, 2: {chatText("kimi-k3", "hel")}},
	}
	body := continuationServer(t, "kimi-k3", f)
	checkCutMessages(t, f.calls(), body, "hel", "")
}

func TestStreamCutMidThinkingEmitsError(t *testing.T) {
	f := &cutChat{
		cuts:  map[int][]string{0: {chatThink("kimi-k3", "think-1")}},
		whole: []string{chatThink("kimi-k3", "rethink"), chatText("kimi-k3", "done"), chatStop("kimi-k3")},
	}
	body := continuationServer(t, "kimi-k3", f)
	checkCutMessages(t, f.calls(), body, "", "think-1")
}

func TestStreamCutMidThinkingOnAnthropicEmitsError(t *testing.T) {
	f := &cutAnthropic{
		cuts:  map[int][]string{0: {anthStart("m", 7), anthThink("think-1")}},
		whole: []string{anthStart("m", 11), anthThink("rethink"), anthText("done"), anthStop(4)},
	}
	body := continuationChatServer(t, "m", f)
	checkCutChat(t, f.calls(), body, "", "think-1")
}

func TestStreamErrorMidReplyEndsAtOnce(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var calls int
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if !first {
			io.WriteString(w, sse("data: "+chatText("kimi-k3", "lo"), "data: "+chatStop("kimi-k3"), "data: [DONE]"))
			return
		}
		io.WriteString(w, sse("data: "+chatText("kimi-k3", "hel"), `data: {"error":{"message":"boom"}}`))
		w.(http.Flusher).Flush()
		select { // said, and not hung up
		case <-r.Context().Done():
		case <-time.After(20 * time.Second):
			t.Error("the error event's read wasn't ended at once")
		}
	}))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "up", Name: "UP", Key: "k", Models: []string{"kimi-k3"}, Chat: up.URL + "/v1"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	body := continuationServerBody(t, "kimi-k3")
	mu.Lock()
	n := calls
	mu.Unlock()
	checkCutMessages(t, n, body, "hel", "")
	if !strings.Contains(body, "boom") {
		t.Errorf("upstream error lost: %s", body)
	}
}

func continuationServerBody(t *testing.T, model string) string {
	t.Helper()
	code, body := post(t, "/v1/messages", `{"model":"up/`+model+`","max_tokens":32000,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 {
		t.Fatalf("status %d: %s", code, body)
	}
	return body
}

func TestStreamCutPreservesRepeatedAndSplitText(t *testing.T) {
	for _, chunks := range [][]string{{"h", "e", "l"}, {"hel", "hel"}, {"hel", "l", "o"}, {"你", "好"}, {" ", "abc", " "}} {
		var events []string
		for _, ch := range chunks {
			events = append(events, chatText("kimi-k3", ch))
		}
		f := &cutChat{cuts: map[int][]string{0: events}}
		body := continuationServer(t, "kimi-k3", f)
		checkCutMessages(t, f.calls(), body, strings.Join(chunks, ""), "")
	}
}
func TestStreamCutOnPlainChatEndsAsBefore(t *testing.T) {
	f := &cutChat{
		cuts:  map[int][]string{0: {chatText("m", "Go's garbage collector is a concurrent, tri-color")}},
		whole: []string{chatText("m", "Go uses a concurrent, tri-color mark-and-sweep garbage collector"), chatStop("m")},
	}
	body := continuationServer(t, "m", f)
	if f.calls() != 1 {
		t.Fatalf("an upstream that re-answers was asked to go on: %d calls", f.calls())
	}
	if got := textOf(body); got != "Go's garbage collector is a concurrent, tri-color" {
		t.Fatalf("client's text = %q, want only the part of the cut reply", got)
	}
	if _, _, errs := messageStops(body); errs != 1 {
		t.Fatalf("no error event in the stream: %s", body)
	}
}

func TestStreamCutDoesNotUseDeepSeekPrefix(t *testing.T) {
	f := &cutChat{
		cuts:  map[int][]string{0: {chatText("deepseek-chat", "hel")}},
		whole: []string{chatText("deepseek-chat", "lo"), chatStop("deepseek-chat")},
	}
	body := continuationServer(t, "deepseek-chat", f)
	checkCutMessages(t, f.calls(), body, "hel", "")
	if path := f.path(0); strings.Contains(path, "/beta/") {
		t.Errorf("unexpected prefix mode: %s", path)
	}
}

func TestStreamCutOnAnthropicEndsAtError(t *testing.T) {
	f := &cutAnthropic{
		cuts:  map[int][]string{0: {anthStart("m", 7), anthText("hel")}},
		whole: []string{anthStart("m", 11), anthText("lo"), anthStop(4)},
	}
	body := continuationChatServer(t, "m", f)
	checkCutChat(t, f.calls(), body, "hel", "")
}

func TestStreamCutPreservesWhitespace(t *testing.T) {
	f := &cutAnthropic{
		cuts:  map[int][]string{0: {anthStart("m", 7), anthText("hel\n")}},
		whole: []string{anthStart("m", 11), anthText("lo"), anthStop(4)},
	}
	body := continuationChatServer(t, "m", f)
	checkCutChat(t, f.calls(), body, "hel\n", "")
}

func TestStreamCutDoesNotInventClosingTextOrCalls(t *testing.T) {
	call := []string{
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"run","input":{}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{}"}}`,
	}
	for _, c := range []struct {
		name, first, rest string
		then              []string
	}{
		{"a code fence's end", "```json\n{\"a\": 1}\n", "```", nil},
		{"a bold phrase's end", "**Note:** take **care", "**", nil},
		{"a code fence's end, then a call", "```json\n{\"a\": 1}\n", "```", call},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &cutAnthropic{
				cuts:  map[int][]string{0: {anthStart("m", 7), anthText(c.first)}},
				whole: append(append([]string{anthStart("m", 11), anthText(c.rest)}, c.then...), anthStop(4)),
			}
			body := continuationChatServer(t, "m", f)
			checkCutChat(t, f.calls(), body, c.first, "")
		})
	}
}

func TestStreamCutDoesNotSubmitPrefill(t *testing.T) {
	f := &cutAnthropic{
		cuts:  map[int][]string{0: {anthStart("m", 7), anthText("hel")}},
		fails: map[int]string{1: `{"type":"error","error":{"type":"invalid_request_error","message":"prefill is not supported for this model"}}`},
	}
	body := continuationChatServer(t, "m", f)
	checkCutChat(t, f.calls(), body, "hel", "")
	if strings.Contains(body, "prefill is not supported") {
		t.Fatalf("sent a prefill: %s", body)
	}
}

func TestStreamCutUsageCountsOnlyOriginalRequest(t *testing.T) {
	f := &cutAnthropic{
		cuts:  map[int][]string{0: {anthStart("m", 7), anthText("hel")}},
		whole: []string{anthStart("m", 11), anthText("lo"), anthStop(4)},
	}
	body := continuationChatServer(t, "m", f)
	checkCutChat(t, f.calls(), body, "hel", "")
	if u := chatUsageOf(body); u != nil && (u["prompt_tokens"] != 7.0 || u["completion_tokens"] != 0.0) {
		t.Errorf("usage %v", u)
	}
	if r := usage.Load(time.Time{}); len(r) != 1 || r[0].Input != 7 || r[0].Output != 0 {
		t.Fatalf("ledger %+v, want 7 input tokens on the only request", r)
	}
}

func TestChatBuildDoesNotMarkPartialHistoryForResumption(t *testing.T) {
	r := &Request{Messages: []Message{
		{Role: "user", Parts: []Part{{Kind: Text, Text: "hi"}}},
		{Role: "assistant", Parts: []Part{{Kind: Thinking, Text: "think-1"}, {Kind: Text, Text: "hel"}}},
	}}
	lastOf := func(body []byte) map[string]any {
		var v struct {
			Messages []map[string]any `json:"messages"`
		}
		if err := json.Unmarshal(body, &v); err != nil {
			t.Fatalf("built request isn't JSON: %v", err)
		}
		return v.Messages[len(v.Messages)-1]
	}
	for _, tc := range [][2]string{{"deepseek-chat", "api.deepseek.com"}, {"kimi-k3", "api.moonshot.cn"}, {"gpt-5", "api.openai.com"}, {"kimi-k3", "localhost"}, {"deepseek-chat", "localhost"}} {
		m := lastOf(buildChat(r, tc[0], tc[1], false))
		if m["prefix"] != nil || m["partial"] != nil || m["role"] != "assistant" || m["content"] != "hel" {
			t.Errorf("%v: unexpected assistant message: %v", tc, m)
		}
	}
}

// doneHold is a Chat upstream that streams a short reply, says it over
// (finish_reason, usage, [DONE]) and then holds the connection open —
// a relay that serves a reply whole and dawdles over the hangup (#5936):
// the client reads the reply, then waits on the translated reply's end,
// which only the hangup said, and gives up first. held closes once the
// reply is over and the connection held.
type doneHold struct {
	mu       sync.Mutex
	n        int
	held     chan struct{}
	heldOnce sync.Once
}

func (f *doneHold) serve(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	io.ReadAll(r.Body)
	f.mu.Lock()
	f.n++
	f.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	fl := w.(http.Flusher)
	write := func(ev string) {
		io.WriteString(w, "data: "+ev+"\n\n")
		fl.Flush()
	}
	write(chatText("glm-5.2", "hello"))
	write(chatStop("glm-5.2"))
	write("[DONE]")
	if f.held != nil {
		f.heldOnce.Do(func() { close(f.held) })
	}
	<-r.Context().Done() // the hangup never comes while the client waits
}

func doneHoldUp(t *testing.T, f *doneHold) *httptest.Server {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { f.serve(t, w, r) }))
	t.Cleanup(up.Close)
	return up
}

func (f *doneHold) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

func TestDoneHoldServesSecondRequest(t *testing.T) {
	f := &doneHold{held: make(chan struct{})}
	for want := 1; want <= 2; want++ {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}"))
		ctx, cancel := context.WithCancel(req.Context())
		cancel()
		rec := httptest.NewRecorder()
		func() {
			defer func() {
				if v := recover(); v != nil {
					t.Fatalf("request %d panicked: %v", want, v)
				}
			}()
			f.serve(t, rec, req.WithContext(ctx))
		}()
		if got := f.calls(); got != want {
			t.Errorf("after request %d, calls = %d", want, got)
		}
		if body := rec.Body.String(); !strings.Contains(body, "data: [DONE]\n\n") {
			t.Errorf("request %d did not finish its reply: %q", want, body)
		}
	}
	select {
	case <-f.held:
	default:
		t.Error("the held signal was not closed")
	}
}

// A Chat upstream that has said its reply over ([DONE]) and holds the
// connection open leaves the client waiting on the translated reply's
// end, which the hangup alone said (#5936, a Codex turn stuck in
// progress on a Chat-only provider): the reply ends whole as soon as
// [DONE] is read, its usage with it, while the upstream still holds.
func TestChatDoneEndsTranslatedReply(t *testing.T) {
	fresh(t)
	f := &doneHold{held: make(chan struct{})}
	up := doneHoldUp(t, f)
	p := provider.Provider{ID: "up", Name: "UP", Key: "k", Models: []string{"glm-5.2"}, Chat: up.URL + "/v1"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New().Handler())
	t.Cleanup(srv.Close)
	res, err := http.Post(srv.URL+"/v1/responses", "application/json",
		strings.NewReader(`{"model":"up/glm-5.2","stream":true,"input":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("%d %s", res.StatusCode, b)
	}
	select {
	case <-f.held:
	case <-time.After(10 * time.Second):
		t.Fatal("the upstream never got to its hold")
	}
	done := make(chan string, 1)
	var usage map[string]any
	go func() {
		var end string
		var text strings.Builder
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			data, ok := strings.CutPrefix(sc.Text(), "data: ")
			if !ok {
				continue
			}
			var ev struct {
				Type     string         `json:"type"`
				Delta    string         `json:"delta"`
				Response map[string]any `json:"response"`
			}
			if json.Unmarshal([]byte(data), &ev) != nil {
				continue
			}
			if ev.Type == "response.output_text.delta" {
				text.WriteString(ev.Delta)
			}
			if ev.Type == "response.completed" || ev.Type == "response.failed" || ev.Type == "response.incomplete" {
				end = ev.Type
				usage, _ = ev.Response["usage"].(map[string]any)
				break
			}
		}
		if end == "response.completed" && text.String() != "hello" {
			end = "text " + text.String()
		}
		done <- end
	}()
	select {
	case end := <-done:
		if end != "response.completed" {
			t.Fatalf("the reply ended %q, want response.completed", end)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no end of the reply while the upstream holds its connection")
	}
	if usage == nil || usage["input_tokens"] != float64(9) || usage["output_tokens"] != float64(4) {
		t.Errorf("completed's usage = %v, want 9 in and 4 out", usage)
	}
}

// holdAfter is an upstream that streams the given events whole and then
// holds the connection (#5936's siblings: Anthropic's message_stop and a
// Responses upstream's response.completed).
func holdAfter(t *testing.T, events ...string) *httptest.Server {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range events {
			io.WriteString(w, e+"\n\n")
		}
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(up.Close)
	return up
}

func endsWhileHeld(t *testing.T, p provider.Provider, path, body, want string) {
	t.Helper()
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New().Handler())
	t.Cleanup(srv.Close)
	res, err := http.Post(srv.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	got := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if strings.Contains(sc.Text(), want) {
				got <- true
				return
			}
		}
		got <- false
	}()
	select {
	case ok := <-got:
		if !ok {
			t.Fatalf("the reply closed without %q", want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no %q while the upstream holds its connection", want)
	}
}

func TestAnthropicStopEndsTranslatedReply(t *testing.T) {
	fresh(t)
	up := holdAfter(t,
		`data: {"type":"message_start","message":{"id":"m","model":"c","usage":{"input_tokens":3}}}`,
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`,
		`data: {"type":"content_block_stop","index":0}`,
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}`,
		`data: {"type":"message_stop"}`)
	endsWhileHeld(t, provider.Provider{ID: "up", Name: "UP", Key: "k", Models: []string{"c"}, Anthropic: up.URL + "/v1"},
		"/v1/responses", `{"model":"up/c","stream":true,"input":[{"role":"user","content":"hi"}]}`, "response.completed")
}

func TestResponsesCompletedEndsTranslatedReply(t *testing.T) {
	fresh(t)
	up := holdAfter(t,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`data: {"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":3,"output_tokens":2}}}`)
	endsWhileHeld(t, provider.Provider{ID: "up", Name: "UP", Key: "k", Models: []string{"c"}, Responses: up.URL + "/v1"},
		"/v1/chat/completions", `{"model":"up/c","stream":true,"messages":[{"role":"user","content":"hi"}]}`, "[DONE]")
}

func TestUsageDuringThinkingKeepsFinalCount(t *testing.T) {
	stream := []string{
		anthStart("m", 25), anthThink("considering"),
		`{"type":"message_delta","delta":{},"usage":{"output_tokens":3}}`,
		anthText("result"), anthStop(17),
	}
	out := continuationChatServer(t, "m", &cutAnthropic{whole: stream})
	u := chatUsageOf(out)
	rows := usage.Load(time.Time{})
	if len(rows) != 1 {
		t.Fatalf("got %d ledger entries, want one", len(rows))
	}
	if u["completion_tokens"] != 17.0 || rows[0].Output != 17 {
		t.Errorf("client %v, ledger %d, want 17 output tokens", u["completion_tokens"], rows[0].Output)
	}
}
