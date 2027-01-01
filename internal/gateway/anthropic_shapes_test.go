package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// strictRelay checks the request as CHCP and Keenc's Vertex relay do
// (pydantic, extra fields forbidden): thinking.display only summarized or
// omitted, and nothing but role and content on a message.
type strictRelay struct {
	mu     sync.Mutex
	bodies []map[string]any
}

func (v *strictRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	json.Unmarshal(b, &m)
	v.mu.Lock()
	v.bodies = append(v.bodies, m)
	v.mu.Unlock()
	var errs []string
	th, _ := m["thinking"].(map[string]any)
	if d, ok := th["display"]; ok && d != "summarized" && d != "omitted" {
		errs = append(errs, fmt.Sprintf("thinking.%s.display: Input should be 'summarized', 'omitted'", th["type"]))
	}
	msgs, _ := m["messages"].([]any)
	for i, x := range msgs {
		for k := range x.(map[string]any) {
			if k != "role" && k != "content" {
				errs = append(errs, fmt.Sprintf("messages.%d.%s: Extra inputs are not permitted", i, k))
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if len(errs) > 0 {
		w.WriteHeader(400)
		e, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]any{"type": "invalid_request_error", "message": strings.Join(errs, "; ")}})
		w.Write(e)
		return
	}
	io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
}

func (v *strictRelay) all() []map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.bodies)
}

func checkMessageShape(t *testing.T, body string, sent []map[string]any, turn int) {
	t.Helper()
	if len(sent) != turn {
		t.Fatalf("after %d turns: %d requests", turn, len(sent))
	}
	var want map[string]any
	if err := json.Unmarshal([]byte(body), &want); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"messages", "system", "output_config", "thinking"} {
		if got := sent[turn-1][key]; !reflect.DeepEqual(got, want[key]) {
			t.Errorf("%s changed: got %v, want %v", key, got, want[key])
		}
	}
}

func TestRelayRefusingClaudeCodesNewShapes(t *testing.T) {
	fresh(t)
	up := &strictRelay{}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "chcp", Name: "CHCP", Key: "k", Anthropic: srv.URL,
		Models: []string{"claude-opus-5.5"}}); err != nil {
		t.Fatal(err)
	}
	nameUpstream(t, "chcp/claude-opus-5.5", "claude-opus-5-5")
	// as Claude Code sends it: an environment system message after the
	// first user message, and the second turn's effort on an empty one
	body := `{"model":"chcp/claude-opus-5.5","max_tokens":64000,` +
		`"thinking":{"type":"adaptive","display":"updates"},"output_config":{"effort":"low"},"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"say pong"}]},` +
		`{"role":"system","content":[{"type":"text","text":"# Environment <cwd>"}],"output_config":{"effort":"high"}},` +
		`{"role":"assistant","content":[{"type":"text","text":"pong"}]},` +
		`{"role":"user","content":[{"type":"text","text":"again"}]},` +
		`{"role":"system","content":[],"output_config":{"effort":"low"}}]}`
	s := New()
	for turn := 1; turn <= 2; turn++ {
		code, out := postTo(t, s, "/v1/messages", body)
		checkReply(t, code, out, 400, "thinking.adaptive.display")
		checkReply(t, code, out, 400, "messages.1.output_config")
		checkMessageShape(t, body, up.all(), turn)
	}
}

// A provider that takes them (Anthropic's own API, a relay passing them
// on) is sent them as Claude Code wrote them; "highlights" goes as
// "summarized" to one that takes only the two.
func TestClaudeCodesNewShapesKeptWhereTaken(t *testing.T) {
	fresh(t)
	up := &adaptiveVendor{}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "anth", Name: "Anth", Key: "k", Anthropic: srv.URL,
		Models: []string{"claude-opus-5-5"}}); err != nil {
		t.Fatal(err)
	}
	body := `{"model":"anth/claude-opus-5-5","max_tokens":64000,"thinking":{"type":"adaptive","display":"updates"},"messages":[` +
		`{"role":"user","content":"hi"},{"role":"system","content":[],"output_config":{"effort":"high"}}]}`
	if code, out := post(t, "/v1/messages", body); code != 200 {
		t.Fatalf("status %d: %s", code, out)
	}
	got := up.last()
	if th, _ := json.Marshal(got["thinking"]); string(th) != `{"display":"updates","type":"adaptive"}` {
		t.Errorf("thinking = %s, want as sent", th)
	}
	msgs, _ := got["messages"].([]any)
	if len(msgs) != 2 || msgs[1].(map[string]any)["output_config"] == nil {
		t.Errorf("messages = %v, want as sent", msgs)
	}

	if got := withDisplay([]byte(`{"thinking":{"type":"adaptive","display":"highlights"}}`), false); string(got) != `{"thinking":{"display":"summarized","type":"adaptive"}}` {
		t.Errorf("highlights = %s", got)
	}
	if got := withDisplay([]byte(`{"thinking":{"type":"adaptive","display":"omitted"}}`), false); string(got) != `{"thinking":{"type":"adaptive","display":"omitted"}}` {
		t.Errorf("omitted = %s, want kept", got)
	}
}

// commandCodeAPI checks messages as Command Code's Provider API does: a
// role other than user or assistant inside messages (#1407), or a block it
// doesn't read in a message's content or a tool_result's (a tool_reference
// beside text too, #7833), is turned away by the message's index alone.
type commandCodeAPI struct {
	mu     sync.Mutex
	bodies []map[string]any
}

func (v *commandCodeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	json.Unmarshal(b, &m)
	v.mu.Lock()
	v.bodies = append(v.bodies, m)
	v.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	msgs, _ := m["messages"].([]any)
	for i, x := range msgs {
		if r := x.(map[string]any)["role"]; r != "user" && r != "assistant" {
			w.WriteHeader(400)
			fmt.Fprintf(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid input at messages.%d.role"}}`, i)
			return
		}
		if !commandCodeReads(x.(map[string]any)["content"]) {
			w.WriteHeader(400)
			fmt.Fprintf(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid input at messages.%d.content"}}`, i)
			return
		}
	}
	io.WriteString(w, `{"model":"claude-sonnet-5-5","id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"OK."}],"stop_reason":"end_turn","usage":{"input_tokens":20,"output_tokens":5}}`)
}

// commandCodeReads is a message's content Command Code takes: a string,
// or blocks of the types it knows, a tool_result's content a string or
// text and image blocks.
func commandCodeReads(c any) bool {
	blocks, ok := c.([]any)
	if !ok {
		_, ok = c.(string)
		return ok
	}
	for _, x := range blocks {
		b, _ := x.(map[string]any)
		switch b["type"] {
		case "text", "image", "document", "thinking", "redacted_thinking", "tool_use":
		case "tool_result":
			inner, ok := b["content"].([]any)
			if !ok {
				continue
			}
			for _, y := range inner {
				if t := y.(map[string]any)["type"]; t != "text" && t != "image" {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}

func (v *commandCodeAPI) all() []map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.bodies)
}

func TestSystemMessageRefusalPreservesPosition(t *testing.T) {
	fresh(t)
	up := &commandCodeAPI{}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "commandcode", Name: "Command Code", Key: "k", Anthropic: srv.URL,
		Models: []string{"claude-sonnet-5-5"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	post := func(turn int, body string) {
		code, out := postTo(t, s, "/v1/messages", body)
		checkReply(t, code, out, 400, "Invalid input at messages.1.role")
		checkMessageShape(t, body, up.all(), turn)
	}
	post(1, `{
    "model": "commandcode/claude-sonnet-5-5",
    "max_tokens": 32,
    "messages": [
      {"role": "user", "content": "Say OK."},
      {"role": "system", "content": "Use concise answers."},
      {"role": "user", "content": "Reply OK."}
    ]
  }`)
	post(2, `{"model":"commandcode/claude-sonnet-5-5","max_tokens":32,`+
		`"system":[{"type":"text","text":"You are Claude Code.","cache_control":{"type":"ephemeral"}}],"messages":[`+
		`{"role":"user","content":"Say OK."},`+
		`{"role":"system","content":[],"output_config":{"effort":"high"}},`+
		`{"role":"assistant","content":[{"type":"text","text":"OK."}]},`+
		`{"role":"user","content":"Reply OK."},`+
		`{"role":"system","content":[{"type":"text","text":"# Environment <cwd>"}]}]}`)
}

func TestSystemMessagesRefusedKeepTheCachePrefix(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		for i, m := range gjson.GetBytes(b, "messages").Array() {
			if m.Get("role").String() == "system" {
				w.WriteHeader(400)
				fmt.Fprintf(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid input at messages.%d.role"}}`, i)
				return
			}
		}
		io.WriteString(w, `{"model":"claude-sonnet-5-5","id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"OK."}],"stop_reason":"end_turn","usage":{"input_tokens":20,"output_tokens":5}}`)
	}))
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Anthropic: srv.URL,
		Models: []string{"claude-sonnet-5-5"}}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	post := func(turn int, msgs ...string) []byte {
		t.Helper()
		body := `{"model":"relay/claude-sonnet-5-5","max_tokens":32,` +
			`"system":[{"type":"text","text":"You are Claude Code.","cache_control":{"type":"ephemeral"}}],` +
			`"tools":[{"name":"Bash","description":"Run a command.","input_schema":{"type":"object","properties":{"command":{"type":"string"}}}}],` +
			`"messages":[` + strings.Join(msgs, ",") + `]}`
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		checkReply(t, rec.Code, rec.Body.String(), 400, "Invalid input at messages.1.role")
		mu.Lock()
		defer mu.Unlock()
		if len(bodies) != turn {
			t.Fatalf("after %d turns: %d sends", turn, len(bodies))
		}
		return bodies[turn-1]
	}
	turn1 := []string{
		`{"role":"user","content":[{"type":"text","text":"List the files."}]}`,
		`{"role":"system","content":"# Environment <cwd>\n<total_tokens>15000000 tokens left</total_tokens>"}`,
		`{"role":"system","content":"<total_tokens>14995210 tokens left</total_tokens>"}`,
		`{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]}`,
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"a.go"}]}`,
		`{"role":"system","content":"<total_tokens>14990122 tokens left</total_tokens>"}`,
	}
	turn2 := append(slices.Clone(turn1),
		`{"role":"assistant","content":[{"type":"tool_use","id":"toolu_2","name":"Bash","input":{"command":"ls -a"}}]}`,
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_2","content":".git a.go"}]}`,
		`{"role":"system","content":"<total_tokens>14984377 tokens left</total_tokens>"}`,
	)
	one, two := post(1, turn1...), post(2, turn2...)
	if s1, s2 := gjson.GetBytes(one, "system").Raw, gjson.GetBytes(two, "system").Raw; s1 != s2 {
		t.Errorf("the system changed between turns:\n%s\n%s", s1, s2)
	}
	m1, m2 := gjson.GetBytes(one, "messages").Array(), gjson.GetBytes(two, "messages").Array()
	if len(m1) == 0 || len(m2) <= len(m1) {
		t.Fatalf("messages went as %d then %d", len(m1), len(m2))
	}
	for i := range m1 {
		if m1[i].Raw != m2[i].Raw {
			t.Errorf("message %d changed between turns:\n%s\n%s", i, m1[i].Raw, m2[i].Raw)
		}
	}
	// nothing the client sent was dropped: every notice is still there once
	for _, n := range []string{"15000000", "14995210", "14990122", "14984377"} {
		if c := strings.Count(string(two), n+" tokens left"); c != 1 {
			t.Errorf("notice %s went %d times, want once", n, c)
		}
	}
}

// A provider that takes system messages inside messages (Anthropic's own
// API) is sent them where the agent put them, and a role refusal over a
// user or assistant message marks nothing.
func TestSystemMessageKeptWhereTaken(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		json.Unmarshal(b, &m)
		mu.Lock()
		bodies = append(bodies, m)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(b), `"bad"`) {
			w.WriteHeader(400)
			io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid input at messages.0.role"}}`)
			return
		}
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "anth", Name: "Anth", Key: "k", Anthropic: srv.URL,
		Models: []string{"claude-sonnet-5-5"}}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	post := func(body string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		return rec.Code
	}
	// refused over its first, a user message: passed on, nothing learned
	if code := post(`{"model":"anth/claude-sonnet-5-5","max_tokens":32,"messages":[{"role":"user","content":"bad"},{"role":"system","content":"Use concise answers."},{"role":"user","content":"Reply OK."}]}`); code != 400 {
		t.Fatalf("status %d, want the refusal passed on", code)
	}
	if code := post(`{"model":"anth/claude-sonnet-5-5","max_tokens":32,"messages":[{"role":"user","content":"Say OK."},{"role":"system","content":"Use concise answers."},{"role":"user","content":"Reply OK."}]}`); code != 200 {
		t.Fatalf("status %d", code)
	}
	mu.Lock()
	defer mu.Unlock()
	last := bodies[len(bodies)-1]
	if m := last["messages"].([]any); len(m) != 3 || m[1].(map[string]any)["role"] != "system" {
		t.Errorf("messages = %v, want the system message where it was", m)
	}
	if _, ok := last["system"]; ok {
		t.Errorf("system = %v, want none added", last["system"])
	}
}

// emptyBlockRelay turns away a message whose content has no block, naming
// it by index and role, in the words esc4u_official's Anthropic-compatible
// relay answered Claude Code's empty system message (the one that carries
// only a turn's effort): "messages.1: system content must contain at least
// one block".
type emptyBlockRelay struct {
	mu     sync.Mutex
	bodies []map[string]any
}

func (v *emptyBlockRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	json.Unmarshal(b, &m)
	v.mu.Lock()
	v.bodies = append(v.bodies, m)
	v.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	msgs, _ := m["messages"].([]any)
	for i, x := range msgs {
		msg := x.(map[string]any)
		if c, ok := msg["content"].([]any); ok && len(c) == 0 {
			w.WriteHeader(400)
			fmt.Fprintf(w, `{"type":"error","error":{"type":"invalid_request_error","message":"messages.%d: %s content must contain at least one block"}}`, i, msg["role"])
			return
		}
	}
	io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"OK."}],"stop_reason":"end_turn","usage":{"input_tokens":20,"output_tokens":5}}`)
}

func (v *emptyBlockRelay) all() []map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.bodies)
}

func emptyBlockGateway(t *testing.T) (*emptyBlockRelay, func(string) (int, string)) {
	t.Helper()
	fresh(t)
	up := &emptyBlockRelay{}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Anthropic: srv.URL,
		Models: []string{"claude-sonnet-5-5"}}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	return up, func(body string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
}

func TestEmptySystemMessageRefusalPreservesPosition(t *testing.T) {
	up, post := emptyBlockGateway(t)
	body := `{"model":"relay/claude-sonnet-5-5","max_tokens":32,"output_config":{"effort":"medium"},` +
		`"system":[{"type":"text","text":"You are Claude Code."}],"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"Say OK."}]},` +
		`{"role":"system","content":[],"output_config":{"effort":"medium"}},` +
		`{"role":"assistant","content":[{"type":"text","text":"OK."}]},` +
		`{"role":"user","content":[{"type":"text","text":"Reply OK."}]},` +
		`{"role":"system","content":[{"type":"text","text":"# Environment <cwd>"}]}]}`
	for turn := 1; turn <= 2; turn++ {
		code, out := post(body)
		checkReply(t, code, out, 400, "messages.1: system content must contain")
		checkMessageShape(t, body, up.all(), turn)
	}
}

// The same words naming a user message are about that message: the 400 goes
// back as it came, and system messages are still sent where the agent put
// them.
func TestEmptyUserMessageRefusalLearnsNothing(t *testing.T) {
	up, post := emptyBlockGateway(t)
	code, out := post(`{"model":"relay/claude-sonnet-5-5","max_tokens":32,"messages":[` +
		`{"role":"system","content":[{"type":"text","text":"Use concise answers."}]},` +
		`{"role":"user","content":[]},` +
		`{"role":"system","content":[],"output_config":{"effort":"medium"}}]}`)
	if code != 400 || !strings.Contains(out, "messages.1: user content must contain at least one block") {
		t.Fatalf("status %d: %s, want the relay's refusal passed on", code, out)
	}
	if n := len(up.all()); n != 1 {
		t.Fatalf("relay asked %d times, want once", n)
	}
	if code, out = post(`{"model":"relay/claude-sonnet-5-5","max_tokens":32,"messages":[` +
		`{"role":"user","content":"Say OK."},` +
		`{"role":"system","content":"Use concise answers."},` +
		`{"role":"user","content":"Reply OK."}]}`); code != 200 {
		t.Fatalf("status %d: %s", code, out)
	}
	sent := up.all()
	last := sent[len(sent)-1]
	if m := last["messages"].([]any); len(m) != 3 || m[1].(map[string]any)["role"] != "system" {
		t.Errorf("messages = %v, want the system message where it was", m)
	}
	if _, ok := last["system"]; ok {
		t.Errorf("system = %v, want none added", last["system"])
	}
}
