package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// #7833's repro, as kongk0ng posted it: Claude Code's turn after ToolSearch
// loaded TaskStop, to Command Code's DeepSeek V4.1 Flash.
const commandCodeRefsRepro = `{
  "model": "commandcode/deepseek/deepseek-v4.1-flash",
  "max_tokens": 32,
  "thinking": {"type": "disabled"},
  "tools": [
    {"name": "ToolSearch", "description": "Find a tool.", "input_schema": {"type": "object", "properties": {"query": {"type": "string"}}, "required": ["query"]}},
    {"name": "TaskStop", "description": "Stop a task.", "input_schema": {"type": "object", "properties": {}}}
  ],
  "messages": [
    {"role": "user", "content": "stop the background task"},
    {"role": "assistant", "content": [
      {"type": "text", "text": "Loading TaskStop."},
      {"type": "tool_use", "id": "call_1", "name": "ToolSearch", "input": {"query": "select:TaskStop"}}
    ]},
    {"role": "user", "content": [
      {"type": "tool_result", "tool_use_id": "call_1", "content": [
        {"type": "tool_reference", "tool_name": "TaskStop"}
      ]}
    ]}
  ]
}`

func commandCodeAt(t *testing.T) (*commandCodeAPI, func(body string) (int, string)) {
	t.Helper()
	fresh(t)
	up := &commandCodeAPI{}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "commandcode", Name: "Command Code", Key: "k", Anthropic: srv.URL,
		Models: []string{"deepseek/deepseek-v4.1-flash"}}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	return up, func(body string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
}

func sentJSON(t *testing.T, m map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// toolSearchAnswer is the tool_result for call_1 in body's messages[i].
func toolSearchAnswer(t *testing.T, m map[string]any, i int) string {
	t.Helper()
	msgs := m["messages"].([]any)
	if i >= len(msgs) {
		t.Fatalf("sent %d messages: %s", len(msgs), sentJSON(t, m))
	}
	b, _ := json.Marshal(msgs[i].(map[string]any)["content"])
	return string(b)
}

func TestCommandCodeContentRefusalPreservesToolSearch(t *testing.T) {
	up, post := commandCodeAt(t)
	for turn := range 2 {
		code, out := post(commandCodeRefsRepro)
		checkReply(t, code, out, 400, "Invalid input at messages.2.content")
		sent := up.all()
		if len(sent) != turn+1 || !hasResultRefs(sentJSON(t, sent[turn])) {
			t.Fatalf("turn %d sent %v", turn, sent)
		}
		if got := toolSearchAnswer(t, sent[turn], 2); !strings.Contains(got, `"tool_name":"TaskStop"`) || strings.Contains(got, "loaded and can be called") {
			t.Fatalf("tool result %s", got)
		}
	}
}

func TestCommandCodeContentRefusalPreservesMessageIndices(t *testing.T) {
	up, post := commandCodeAt(t)
	code, out := post(`{"model":"commandcode/deepseek/deepseek-v4.1-flash","max_tokens":32,
		"tools":[{"name":"ToolSearch","description":"Find a tool.","input_schema":{"type":"object","properties":{"query":{"type":"string"}}}},
			{"name":"TaskStop","description":"Stop a task.","input_schema":{"type":"object","properties":{}},"defer_loading":true}],
		"messages":[
			{"role":"user","content":"stop the background task"},
			{"role":"system","content":[{"type":"text","text":"# Environment <cwd>"}]},
			{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"ToolSearch","input":{"query":"select:TaskStop"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":[{"type":"text","text":"Found 1 tool."},{"type":"tool_reference","tool_name":"TaskStop"}]}]}]}`)
	checkReply(t, code, out, 400, "Invalid input at messages.1.role")
	sent := up.all()
	if len(sent) != 1 || ccRoles(sent[0]) != "user,system,assistant,user" {
		t.Fatalf("messages changed: %v", sent)
	}
	got := toolSearchAnswer(t, sent[0], 3)
	if !strings.Contains(got, "Found 1 tool.") || !strings.Contains(got, `"tool_reference"`) || !strings.Contains(got, `"tool_name":"TaskStop"`) || !strings.Contains(string(sentJSON(t, sent[0])), `"defer_loading":true`) {
		t.Fatalf("tool reference or definition changed: %v", sent[0])
	}
}

func TestCommandCodeContentRefusalAtToolDefinition(t *testing.T) {
	up, post := commandCodeAt(t)
	code, out := post(`{"model":"commandcode/deepseek/deepseek-v4.1-flash","max_tokens":32,
		"tools":[{"name":"ToolSearch","description":"Find a tool.","input_schema":{"type":"object","properties":{"query":{"type":"string"}}}}],
		"messages":[
			{"role":"user","content":"stop the background task"},
			{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"ToolSearch","input":{"query":"select:TaskStop"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":[{"type":"tool_definition","definition":{"name":"TaskStop","description":"Stop a task.","input_schema":{"type":"object"}}}]}]}]}`)
	checkReply(t, code, out, 400, "Invalid input at messages.2.content")
	sent := up.all()
	if len(sent) != 1 {
		t.Fatalf("requests %d", len(sent))
	}
	if got := toolSearchAnswer(t, sent[0], 2); !strings.Contains(got, `"tool_definition"`) || !strings.Contains(got, `"name":"TaskStop"`) {
		t.Fatalf("tool definition %s", got)
	}
	if tools := sent[0]["tools"].([]any); len(tools) != 1 || tools[0].(map[string]any)["name"] != "ToolSearch" {
		t.Fatalf("rewritten tool list %v", tools)
	}
}

// A content refusal at a message with no reference (or deferred block) in
// it is about something else in that message, and one naming a block inside
// a message's content is about that block: each 400 goes back as it came,
// asked once, and nothing is learned, so the references still go to a
// vendor that read them before.
func TestContentRefusalWithoutAReferencePassedOn(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		said := ""
		switch {
		case strings.Contains(string(b), "bad turn"):
			said = "Invalid input at messages.0.content"
		case strings.Contains(string(b), "bad block"):
			said = "messages.2.content.0: unexpected `tool_use_id` found in `tool_result` blocks: call_1"
		}
		if said != "" {
			w.WriteHeader(400)
			e, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]any{"type": "invalid_request_error", "message": said}})
			w.Write(e)
			return
		}
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "anth", Name: "Anth", Key: "k", Anthropic: srv.URL,
		Models: []string{"deepseek/deepseek-v4.1-flash"}}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	post := func(first string) (int, string) {
		body := strings.Replace(strings.Replace(commandCodeRefsRepro, "commandcode/", "anth/", 1), "stop the background task", first, 1)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
	asked := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), bodies...)
	}
	for i, first := range []string{"bad turn", "bad block"} {
		code, out := post(first)
		if code != 400 || !strings.Contains(out, "messages.") {
			t.Fatalf("%s: status %d: %s, want the refusal passed on", first, code, out)
		}
		if n := len(asked()); n != i+1 {
			t.Fatalf("%s: asked %d times, want once", first, n-i)
		}
	}
	if code, out := post("stop the background task"); code != 200 {
		t.Fatalf("status %d: %s", code, out)
	}
	if b := asked(); !hasResultRefs([]byte(b[len(b)-1])) {
		t.Errorf("the reference went as text, though nothing refused it: %s", b[len(b)-1])
	}
}
