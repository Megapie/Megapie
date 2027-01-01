package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// thinkingAPI is Command Code's Anthropic endpoint over a top-level thinking
// field it doesn't read: every such request is "Invalid input at thinking".
// What it turns away is the display value, or the whole field.
type thinkingAPI struct {
	mu     sync.Mutex
	bodies []map[string]any
	whole  bool // the field itself is refused, not just a display
}

func (v *thinkingAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	json.Unmarshal(b, &m)
	v.mu.Lock()
	v.bodies = append(v.bodies, m)
	v.mu.Unlock()
	th, _ := m["thinking"].(map[string]any)
	bad := th != nil && v.whole
	if d, ok := th["display"]; ok && d != "summarized" && d != "omitted" {
		bad = true
	}
	if bad {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid input at thinking"}}`)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[{"type":"text","text":"OK."}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":2}}`)
}

func (v *thinkingAPI) all() []map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.bodies)
}

func thinkingGateway(t *testing.T, whole bool) (*thinkingAPI, func(string) (int, string)) {
	t.Helper()
	fresh(t)
	up := &thinkingAPI{whole: whole}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "commandcode", Name: "Command Code", Key: "k", Anthropic: srv.URL,
		Models: []string{"claude-sonnet-5-5"}}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler() // one gateway, which learns
	return up, func(body string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
}

func ccThinkingOf(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	th, _ := m["thinking"].(map[string]any)
	return th
}

func TestCommandCodeThinkingDisplayRefusalIsReturned(t *testing.T) {
	up, post := thinkingGateway(t, false)
	body := `{"model":"commandcode/claude-sonnet-5-5","max_tokens":32,` +
		`"thinking":{"type":"adaptive","display":"updates"},` +
		`"messages":[{"role":"user","content":"Say OK."}]}`
	for turn := range 2 {
		code, out := post(body)
		checkReply(t, code, out, 400, "Invalid input at thinking")
		sent := up.all()
		if len(sent) != turn+1 {
			t.Fatalf("turn %d sent %d times in total", turn, len(sent))
		}
		th := ccThinkingOf(t, sent[turn])
		if th["type"] != "adaptive" || th["display"] != "updates" {
			t.Fatalf("turn %d changed: %v", turn, sent[turn])
		}
	}
}

func TestCommandCodeThinkingFieldRefusalIsReturned(t *testing.T) {
	up, post := thinkingGateway(t, true)
	body := `{"model":"commandcode/claude-sonnet-5-5","max_tokens":32,` +
		`"thinking":{"type":"enabled","budget_tokens":1024},` +
		`"messages":[{"role":"user","content":"Say OK."}]}`
	for turn := range 2 {
		code, out := post(body)
		checkReply(t, code, out, 400, "Invalid input at thinking")
		sent := up.all()
		if len(sent) != turn+1 {
			t.Fatalf("turn %d sent %d times in total", turn, len(sent))
		}
		th := ccThinkingOf(t, sent[turn])
		if th["type"] != "adaptive" || th["display"] != "summarized" || sent[turn]["output_config"].(map[string]any)["effort"] != "low" {
			t.Fatalf("turn %d changed: %v", turn, sent[turn])
		}
	}
}

// commandCodeClaude is Command Code's Anthropic endpoint as a Claude Code
// turn with an effort and a thinking display meets it: the system message
// inside messages is refused first, and once that is gone the thinking
// display it doesn't know is refused next.
type commandCodeClaude struct {
	mu     sync.Mutex
	bodies []map[string]any
}

func (v *commandCodeClaude) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	json.Unmarshal(b, &m)
	v.mu.Lock()
	v.bodies = append(v.bodies, m)
	v.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	msgs, _ := m["messages"].([]any)
	for i, x := range msgs {
		if role := x.(map[string]any)["role"]; role != "user" && role != "assistant" {
			w.WriteHeader(400)
			fmt.Fprintf(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid discriminator value. Expected 'user' | 'assistant' at messages.%d.role"}}`, i)
			return
		}
	}
	if th, _ := m["thinking"].(map[string]any); th != nil {
		if d, _ := th["display"].(string); d != "" && d != "summarized" && d != "omitted" {
			w.WriteHeader(400)
			io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid input at thinking"}}`)
			return
		}
	}
	io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[{"type":"text","text":"OK."}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":2}}`)
}

func (v *commandCodeClaude) all() []map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.bodies)
}

func ccRoles(m map[string]any) string {
	var rs []string
	for _, x := range m["messages"].([]any) {
		rs = append(rs, x.(map[string]any)["role"].(string))
	}
	return strings.Join(rs, ",")
}

func TestCommandCodeSystemRefusalPreservesThinking(t *testing.T) {
	fresh(t)
	up := &commandCodeClaude{}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "commandcode", Name: "Command Code", Key: "k", Anthropic: srv.URL,
		Models: []string{"claude-sonnet-5-5"}}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	post := func(body string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
	body := `{"model":"commandcode/claude-sonnet-5-5","max_tokens":32,` +
		`"thinking":{"type":"adaptive","display":"updates"},` +
		`"messages":[{"role":"user","content":"Say OK."},` +
		`{"role":"system","content":"Use concise answers."},` +
		`{"role":"user","content":"Reply OK."}]}`
	for turn := range 2 {
		code, out := post(body)
		checkReply(t, code, out, 400, "at messages.1.role")
		sent := up.all()
		if len(sent) != turn+1 {
			t.Fatalf("turn %d sent %d times in total", turn, len(sent))
		}
		th := ccThinkingOf(t, sent[turn])
		if ccRoles(sent[turn]) != "user,system,user" || th["type"] != "adaptive" || th["display"] != "updates" {
			t.Fatalf("turn %d changed: %v", turn, sent[turn])
		}
	}
}
