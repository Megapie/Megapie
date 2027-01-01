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

// ferock's refusal, as Command Code's plugin passed it on (Discord,
// 2026-10-30), up to where the report was cut.
const boundRefusalText = `messages.3.content.20: Invalid signature in thinking block. The block is bound to a different conversation. Remove the block, or set thinking.block_binding.prefix_mismatch_behavior to "drop_block". That setting requires the thinking-binding-controls-2026-08-01 value in the anthropic-beta header. The system`

// boundClaude answers as Claude does a conversation it signed only part
// of: the first thinking block whose signature is in foreign is refused,
// named where it is, in Anthropic's error body (magpie's reply puts the
// provider's name before it: "Command Code: {...}"); any other request is
// answered. said is what Claude refuses with (%d %d: message, block).
type boundClaude struct {
	mu      sync.Mutex
	bodies  []string
	foreign []string
	said    string
	// stream: the reply is Anthropic's stream, as a plugin's account wants
	stream bool
}

func (c *boundClaude) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	c.bodies = append(c.bodies, string(b))
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	for mi, m := range gjson.GetBytes(b, "messages").Array() {
		for bi, blk := range m.Get("content").Array() {
			if blk.Get("type").String() == "thinking" && slices.Contains(c.foreign, blk.Get("signature").String()) {
				w.WriteHeader(400)
				msg := c.said
				if strings.Contains(msg, "%") {
					msg = fmt.Sprintf(msg, mi, bi)
				}
				e, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]any{"type": "invalid_request_error", "message": msg}})
				w.Write(e)
				return
			}
		}
	}
	if c.stream {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
			`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`,
			`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`,
			`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
			`event: message_stop`+"\n"+`data: {"type":"message_stop"}`))
		return
	}
	io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
}

func (c *boundClaude) sent() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.bodies)
}

// boundConversation is a Claude Code conversation whose message 3 has
// the refused block at 20, as ferock's had: thinking signed ok-<i> before
// it, other-20 there, and a later turn's thinking after it.
func boundConversation(model string) string {
	var blocks []string
	for i := 0; i < 20; i += 2 {
		blocks = append(blocks,
			fmt.Sprintf(`{"type":"thinking","thinking":"step %d","signature":"ok-%d"}`, i, i),
			fmt.Sprintf(`{"type":"text","text":"note %d"}`, i+1))
	}
	blocks = append(blocks,
		`{"type":"thinking","thinking":"from elsewhere","signature":"other-20"}`,
		`{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"a.go"}}`)
	return `{"model":"` + model + `","max_tokens":4096,"thinking":{"type":"adaptive"},"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"hi"}]},` +
		`{"role":"assistant","content":[{"type":"thinking","thinking":"first","signature":"ok-a"},{"type":"text","text":"hello"}]},` +
		`{"role":"user","content":[{"type":"text","text":"read a.go"}]},` +
		`{"role":"assistant","content":[` + strings.Join(blocks, ",") + `]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"package a"}]},` +
		`{"role":"assistant","content":[{"type":"thinking","thinking":"later","signature":"later-5"},{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"b.go"}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"t2","content":"package b"}]}]}`
}

// signatures lists a body's thinking signatures, in order.
func signatures(body string) []string {
	var out []string
	for _, m := range gjson.Get(body, "messages").Array() {
		for _, b := range m.Get("content").Array() {
			if b.Get("type").String() == "thinking" {
				out = append(out, b.Get("signature").String())
			}
		}
	}
	return out
}

func checkRefusedConversation(t *testing.T, s *Server, up *boundClaude, body, detail string) {
	t.Helper()
	before := len(up.sent())
	code, out := postTo(t, s, "/v1/messages", body)
	checkReply(t, code, out, 400, detail)
	sent := up.sent()
	if len(sent) != before+1 {
		t.Fatalf("got %d sends, want 1", len(sent)-before)
	}
	got, want := gjson.Get(sent[before], "messages").Value(), gjson.Get(body, "messages").Value()
	if up.stream {
		msgs := want.([]any)
		last := msgs[len(msgs)-1].(map[string]any)["content"].([]any)
		last[0].(map[string]any)["cache_control"] = map[string]any{"type": "ephemeral"}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("changed messages: got %v, want %v", got, want)
	}
}

func TestBoundThinkingPreserved(t *testing.T) {
	fresh(t)
	up := &boundClaude{foreign: []string{"other-20"}, said: "messages.%d.content.%d: Invalid signature in thinking block. The block is bound to a different conversation. Remove the block, or set thinking.block_binding.prefix_mismatch_behavior to \"drop_block\"."}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	other := &boundClaude{}
	srv2 := httptest.NewServer(other)
	t.Cleanup(srv2.Close)
	for _, p := range []provider.Provider{
		{ID: "relay", Name: "Relay", Key: "k", Anthropic: srv.URL, Models: []string{"claude-opus-5-5"}},
		{ID: "relay2", Name: "Relay Two", Key: "k", Anthropic: srv2.URL, Models: []string{"claude-opus-5-5"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	s := New()
	for range 2 {
		checkRefusedConversation(t, s, up, boundConversation("relay/claude-opus-5-5"), "messages.3.content.20: Invalid signature")
	}
	postProto(t, s, "/v1/messages", boundConversation("relay2/claude-opus-5-5"))
	if got := other.sent(); len(got) != 1 || len(signatures(got[0])) != 13 {
		t.Errorf("another provider sent %d requests, signatures %v, want all 13 once", len(got), got)
	}
}

// A refusal over something else, DeepSeek's wanting its thinking back
// among them, is passed on as it came: one request, every block kept.
func TestOtherRefusalKeepsThinking(t *testing.T) {
	fresh(t)
	up := &boundClaude{foreign: []string{"other-20"}, said: "messages.%d.content.%d: The `content[].thinking` in the thinking mode must be passed back to the API"}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "ds", Name: "DS", Key: "k", Anthropic: srv.URL, Models: []string{"claude-opus-5-5"}}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(boundConversation("ds/claude-opus-5-5")))
	req.Header.Set("anthropic-version", "2023-06-01")
	New().Handler().ServeHTTP(rec, req)
	if rec.Code == 200 {
		t.Fatalf("status 200, want the refusal")
	}
	if sent := up.sent(); len(sent) != 1 || len(signatures(sent[0])) != 13 {
		t.Errorf("asked %d times, want once with every block", len(sent))
	}
}

// withoutThinkingBlocks leaves a message that had only thinking out, and
// a body with nothing to leave out byte for byte.
func TestWithoutThinkingBlocks(t *testing.T) {
	body := []byte(`{"model":"m","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":[{"type":"redacted_thinking","data":"x"}]},{"role":"user","content":"go"}]}`)
	got := withoutThinkingBlocks(body, func(int, int, gjson.Result) bool { return true })
	if r := gjson.GetBytes(got, "messages.#.role").Raw; r != `["user","user"]` {
		t.Errorf("roles %s, want the empty assistant message gone", r)
	}
	if got := withoutThinkingBlocks(body, func(int, int, gjson.Result) bool { return false }); string(got) != string(body) {
		t.Errorf("changed with nothing to leave out: %s", got)
	}
}

func TestPluginBoundThinkingPreserved(t *testing.T) {
	up := &boundClaude{foreign: []string{"other-20"}, stream: true, said: "messages.%d.content.%d: Invalid signature in thinking block. The block is bound to a different conversation."}
	pid := besideFake(t, "commandcode", up)
	checkRefusedConversation(t, New(), up, boundConversation(pid+"/fake-claude"), "messages.3.content.20: Invalid signature")
}

func TestThoughtSignatureRefusalPreservesThinking(t *testing.T) {
	fresh(t)
	up := &boundClaude{
		foreign: []string{"0123456789abcdef0123456789abcdef"},
		said:    "Invalid thought signature.",
	}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{
		ID:        "relay",
		Name:      "Relay",
		Key:       "k",
		Anthropic: srv.URL,
		Models:    []string{"gemini-model"},
	}); err != nil {
		t.Fatal(err)
	}
	s := New()

	raw, err := json.Marshal(map[string]any{
		"model":      "relay/gemini-model",
		"max_tokens": 1024,
		"thinking":   map[string]any{"type": "adaptive"},
		"messages": []map[string]any{
			{"role": "user", "content": "what is 3+3?"},
			{
				"role": "assistant",
				"content": []map[string]any{
					{"type": "thinking", "thinking": "3+3=6", "signature": "0123456789abcdef0123456789abcdef"},
					{"type": "text", "text": "6"},
				},
			},
			{"role": "user", "content": "answer again"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)

	for range 2 {
		checkRefusedConversation(t, s, up, body, "Invalid thought signature.")
	}
}

func TestThoughtSignatureRefusalPreservesMessagesOnSharedRelay(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var seen []struct {
		model string
		sigs  []string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		model := gjson.GetBytes(b, "model").String()
		sigs := signatures(string(b))
		mu.Lock()
		seen = append(seen, struct {
			model string
			sigs  []string
		}{model: model, sigs: sigs})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if model == "gemini-model" && slices.Contains(sigs, "ds-sig-1") {
			w.WriteHeader(400)
			// JSON-escaped \u0020 inside "Invalid thought signature."
			io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Invalid\u0020thought signature."}}`)
			return
		}
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"`+model+`","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{
		ID:        "relay",
		Name:      "Relay",
		Key:       "k",
		Anthropic: srv.URL,
		Models:    []string{"gemini-model", "deepseek-model"},
	}); err != nil {
		t.Fatal(err)
	}
	s := New()
	reqFor := func(model string) string {
		raw, err := json.Marshal(map[string]any{
			"model":      model,
			"max_tokens": 1024,
			"thinking":   map[string]any{"type": "adaptive"},
			"messages": []map[string]any{
				{"role": "user", "content": "what is 3+3?"},
				{
					"role": "assistant",
					"content": []map[string]any{
						{"type": "thinking", "thinking": "3+3=6", "signature": "ds-sig-1"},
						{"type": "text", "text": "6"},
					},
				},
				{"role": "user", "content": "continue"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}

	for range 2 {
		code, out := postTo(t, s, "/v1/messages", reqFor("relay/gemini-model"))
		if code != 400 || gjson.Get(out, "error.message").String() != "Invalid thought signature." {
			t.Fatalf("got %d %s", code, out)
		}
	}
	postProto(t, s, "/v1/messages", reqFor("relay/deepseek-model"))

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 3 {
		t.Fatalf("got %d sends, want 3: %+v", len(seen), seen)
	}
	for i, model := range []string{"gemini-model", "gemini-model", "deepseek-model"} {
		if seen[i].model != model || !slices.Equal(seen[i].sigs, []string{"ds-sig-1"}) {
			t.Errorf("request %d=%+v, want %s with ds-sig-1", i, seen[i], model)
		}
	}
}
