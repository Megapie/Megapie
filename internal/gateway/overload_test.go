package gateway

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// What the ChatGPT backend sent Aliceonly's Codex on plus-B (#1418): a 200
// and the frames before a reply, nothing said, and 36s on the response
// failed with server_is_overloaded.
var overloadedLead = []string{
	`event: response.created` + "\n" + `data: {"type":"response.created","response":{"id":"r0","status":"in_progress"}}`,
	`event: response.in_progress` + "\n" + `data: {"type":"response.in_progress","response":{"id":"r0","status":"in_progress"}}`,
	`event: codex.rate_limits` + "\n" + `data: {"type":"codex.rate_limits","plan_type":"plus","rate_limits":{"allowed":true}}`,
}

const overloadedFailed = `event: response.failed` + "\n" + `data: {"type":"response.failed","response":{"id":"r0","status":"failed","error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}}`

func TestCodexStreamEndsAtOverload(t *testing.T) {
	fresh(t)
	failed := reply{200, "text/event-stream", sse(append(slices.Clone(overloadedLead), overloadedFailed)...)}
	done := reply{200, "text/event-stream", sse(
		`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"r1","status":"completed","output":[]}}`)}
	a := &scripted{replies: []reply{failed, done}}
	b := &scripted{replies: []reply{failed}}
	responsesOn(t, "a", a)
	responsesOn(t, "b", b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	code, body := sendTo(New(), "/v1/responses", strings.Replace(codexAsk, "group/g", "auto/m", 1))
	if code != 200 || strings.Contains(body, "hello") || !strings.Contains(body, "server_is_overloaded") || a.n != 1 || b.n != 0 {
		t.Fatalf("%d %q (a %d, b %d)", code, body, a.n, b.n)
	}
}

// slowFrames is a Responses upstream that sends the frames before a reply
// at once and, after wait, its end: then (the request's n-th, from 0).
type slowFrames struct {
	wait time.Duration
	then func(n int) string
	mu   sync.Mutex
	n    int
}

func (s *slowFrames) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.ReadAll(r.Body)
	if !strings.HasSuffix(r.URL.Path, "/responses") {
		http.NotFound(w, r)
		return
	}
	s.mu.Lock()
	n := s.n
	s.n++
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(200)
	io.WriteString(w, sse(overloadedLead...))
	w.(http.Flusher).Flush()
	select {
	case <-time.After(s.wait):
	case <-r.Context().Done():
		return
	}
	io.WriteString(w, s.then(n))
}

func TestCodexHeardWithinItsIdleTimeout(t *testing.T) {
	w := watchEvery
	watchEvery = 10 * time.Millisecond
	t.Cleanup(func() { watchEvery = w })
	fresh(t)
	const wait = 4 * time.Second
	a := &slowFrames{wait: 700 * time.Millisecond, then: func(int) string { return sse(overloadedFailed) }}
	b := &slowFrames{wait: wait, then: func(int) string {
		return sse(`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"hello"}`,
			`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"r1","status":"completed","output":[]}}`)
	}}
	for id, up := range map[string]http.Handler{"a": a, "b": b} {
		srv := httptest.NewServer(up)
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k", Models: []string{"m"}, Responses: srv.URL + "/v1"}); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "m", "a/m", "b/m")
	gw := httptest.NewServer(New().Handler())
	t.Cleanup(gw.Close)
	start := time.Now()
	res, err := http.Post(gw.URL+"/v1/responses", "application/json", strings.NewReader(strings.Replace(codexAsk, "group/g", "auto/m", 1)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var first time.Duration
	var got strings.Builder
	rd := bufio.NewReader(res.Body)
	for {
		ln, err := rd.ReadString('\n')
		got.WriteString(ln)
		if first == 0 && strings.HasPrefix(ln, "data:") {
			first = time.Since(start)
		}
		if err != nil {
			break
		}
	}
	// a failed at 0.7s and b, held, would have gone at 4.7s: b's frames
	// go at 2s, Codex's idle timeout here, and its reply after them
	if first == 0 || first > 3500*time.Millisecond {
		t.Fatalf("Codex's first event came after %s:\n%s", first, got.String())
	}
	if strings.Contains(got.String(), "hello") || !strings.Contains(got.String(), "server_is_overloaded") || a.n != 1 || b.n != 0 {
		t.Fatalf("the stream:\n%s", got.String())
	}

	fresh(t)
	a.n, b.n = 0, 0
	a.wait, b.wait = 600*time.Millisecond, 600*time.Millisecond
	b.then = a.then
	for id, up := range map[string]http.Handler{"a": a, "b": b} {
		srv := httptest.NewServer(up)
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k", Models: []string{"m"}, Responses: srv.URL + "/v1"}); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "m", "a/m", "b/m")
	gw2 := httptest.NewServer(New().Handler())
	t.Cleanup(gw2.Close)
	start = time.Now()
	res2, err := http.Post(gw2.URL+"/v1/responses", "application/json", strings.NewReader(strings.Replace(codexAsk, "group/g", "auto/m", 1)))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res2.Body)
	res2.Body.Close()
	if took := time.Since(start); took > 3*time.Second || !strings.Contains(string(body), "server_is_overloaded") || a.n != 1 || b.n != 0 {
		t.Fatalf("after %s (a %d, b %d):\n%s", took, a.n, b.n, body)
	}
}

// What only frames a reply, or isn't known, doesn't let a stream through;
// text, reasoning, a call or a reply's end does.
func TestStreamEventUnknownOnlyFrames(t *testing.T) {
	for _, x := range []struct {
		ev   string
		kind int
	}{
		{`data: {"type":"keepalive"}`, eventLead},
		{`event: response.rate_limits.updated` + "\n" + `data: {"type":"response.rate_limits.updated"}`, eventLead},
		{`data: {"type":"response.output_item.added","item":{"type":"compaction_summary"}}`, eventLead},
		{`data: {"x":1}`, eventLead},
		{`data: {}`, eventLead},
		{`data: {"type":"response.output_item.added","item":{"type":"web_search_call","id":"ws"}}`, eventContent},
		{`data: {"type":"response.output_item.added","item":{"type":"mcp_list_tools"}}`, eventContent},
		{`data: {"type":"response.web_search_call.searching","item_id":"ws"}`, eventContent},
		{`data: {"type":"response.function_call_arguments.delta","delta":"{"}`, eventContent},
		{`data: {"type":"response.custom_tool_call_input.delta","delta":"x"}`, eventContent},
		{`data: {"type":"response.output_text.annotation.added"}`, eventContent},
		{`data: {"type":"response.refusal.delta","delta":"no"}`, eventContent},
		{`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"s","name":"web_search"}}`, eventContent},
		{`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"container_upload"}}`, eventLead},
		{`event: message_stop` + "\n" + `data: {"type":"message_stop"}`, eventContent},
		{`data: [DONE]`, eventContent},
	} {
		if k, _, _ := streamEvent([]byte(x.ev)); k != x.kind {
			t.Errorf("streamEvent(%s) = %d, want %d", x.ev, k, x.kind)
		}
	}
}
