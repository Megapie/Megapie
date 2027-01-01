package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// geminiBridge answers as an Anthropic endpoint that bridges to Gemini:
// every system block, a {role: "system"} message's too, goes into
// Gemini's systemInstruction, which holds text alone, and any other block
// there is refused in words that name no message (angin_Lv on X, two
// relays). status is the refusal's: 400, or a converter's 500.
type geminiBridge struct {
	status int
	mu     sync.Mutex
	bodies []string
}

func (v *geminiBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	v.mu.Lock()
	v.bodies = append(v.bodies, string(b))
	v.mu.Unlock()
	refused := false
	for _, m := range gjson.GetBytes(b, "messages").Array() {
		if m.Get("role").String() != "system" {
			continue
		}
		for _, bl := range m.Get("content").Array() {
			if bl.Get("type").String() != "text" {
				refused = true
			}
		}
	}
	for _, bl := range gjson.GetBytes(b, "system").Array() {
		if bl.Get("type").String() != "text" {
			refused = true
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if refused {
		w.WriteHeader(v.status)
		io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"GenAI systemInstruction can only represent text system blocks"}}`)
		return
	}
	if gjson.GetBytes(b, "stream").Bool() {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"m\",\"content\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n"+
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"+
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\n"+
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"+
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n"+
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		return
	}
	io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
}

func (v *geminiBridge) sent() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.bodies...)
}

func TestGeminiBridgeTakesSystemTextOnly(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			fresh(t)
			bridge := &geminiBridge{status: status}
			bSrv := httptest.NewServer(bridge)
			t.Cleanup(bSrv.Close)
			takes := &geminiBridge{status: status}
			tSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				takes.mu.Lock()
				takes.bodies = append(takes.bodies, string(b))
				takes.mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
			}))
			t.Cleanup(tSrv.Close)
			for _, p := range []provider.Provider{
				{ID: "bridge", Name: "Bridge", Key: "k", Anthropic: bSrv.URL, Models: []string{"claude-opus-5-5", "claude-sonnet-5-5"}},
				{ID: "takes", Name: "Takes", Key: "k", Anthropic: tSrv.URL, Models: []string{"claude-opus-5-5", "claude-sonnet-5-5"}},
			} {
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			h := New().Handler()
			post := func(body string, want int) {
				t.Helper()
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
				if rec.Code != want || want >= 400 && !strings.Contains(rec.Body.String(), "GenAI systemInstruction") {
					t.Fatalf("status %d: %s", rec.Code, rec.Body)
				}
			}
			turn := advisorTurn("bridge/claude-sonnet-5-5", "bridge/claude-opus-5-5")
			if gjson.Get(turn, "messages.1.role").String() != "system" || gjson.Get(turn, "messages.1.content.1.type").String() != "tool_addition" ||
				gjson.Get(turn, "messages.1.content.1.tool.name").String() != "advisor" {
				t.Fatalf("not the reported shape: %s", gjson.Get(turn, "messages").Raw)
			}
			post(turn, status)
			sent := bridge.sent()
			if len(sent) != 1 || !strings.Contains(sent[0], `"tool_addition"`) {
				t.Fatalf("first request %q", sent)
			}
			post(turn, status)
			sent = bridge.sent()
			if len(sent) != 2 || !strings.Contains(sent[1], `"tool_addition"`) {
				t.Fatalf("both requests should include tool_addition: %q", sent)
			}
			again := sent[1]
			sys := gjson.Get(again, `messages.#(role=="system")`)
			if !strings.Contains(sys.Raw, "# Advisor Tool") && !strings.Contains(sys.Raw, "advisor") {
				t.Errorf("the advisor's instructions were lost: %s", gjson.Get(again, "messages").Raw)
			}
			if gjson.Get(again, `system`).Raw != gjson.Get(sent[0], `system`).Raw {
				t.Errorf("the top-level system changed on the second try:\n%s\n%s", gjson.Get(sent[0], "system").Raw, gjson.Get(again, "system").Raw)
			}
			// a provider that takes them keeps getting them
			post(advisorTurn("takes/claude-sonnet-5-5", "takes/claude-opus-5-5"), 200)
			if got := takes.sent(); len(got) != 1 || !strings.Contains(got[0], `"tool_addition"`) {
				t.Fatalf("a provider that takes tool_addition was sent %q", got)
			}
		})
	}
}

// A 500 in other words is the upstream's own failure: passed on as it
// came, and nothing learned from it.
func TestServerErrorNotReadAsAShape(t *testing.T) {
	fresh(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(500)
		io.WriteString(w, `{"type":"error","error":{"type":"api_error","message":"messages.1: upstream failed"}}`)
	}))
	t.Cleanup(srv.Close)
	p := provider.Provider{ID: "bridge", Name: "Bridge", Key: "k", Anthropic: srv.URL, Models: []string{"claude-opus-5-5", "claude-sonnet-5-5"}}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	s := New()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(advisorTurn("bridge/claude-sonnet-5-5", "bridge/claude-opus-5-5"))))
	if rec.Code < 500 || !strings.Contains(rec.Body.String(), "upstream failed") {
		t.Errorf("status %d: %s", rec.Code, rec.Body)
	}
}

func TestGeminiBridgeAdvisorRunHere(t *testing.T) {
	fresh(t)
	bridge := &geminiBridge{status: http.StatusBadRequest}
	bSrv := httptest.NewServer(bridge)
	t.Cleanup(bSrv.Close)
	for _, p := range []provider.Provider{
		{ID: "bridge", Name: "Bridge", Key: "k", Anthropic: bSrv.URL, Models: []string{"claude-sonnet-5-5"}},
		{ID: "other", Name: "Other", Key: "k", Anthropic: bSrv.URL, Models: []string{"claude-opus-5-5"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(advisorTurn("bridge/claude-sonnet-5-5", "other/claude-opus-5-5"))))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "GenAI systemInstruction") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	sent := bridge.sent()
	if len(sent) != 1 || !strings.Contains(sent[0], `"tool_addition"`) {
		t.Fatalf("expected one request with tool_addition, got %q", sent)
	}
	if !gjson.Get(sent[0], `tools.#(name=="advisor")`).Exists() {
		t.Errorf("MegaPie's advisor tool was lost: %s", gjson.Get(sent[0], "tools").Raw)
	}
}

func TestGeminiBridgeDisableParallelToolUse(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var seen []struct {
		model string
		flag  bool
		typeS string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		model := gjson.GetBytes(b, "model").String()
		flag := gjson.GetBytes(b, "tool_choice.disable_parallel_tool_use").Exists()
		typeS := gjson.GetBytes(b, "tool_choice.type").String()
		mu.Lock()
		seen = append(seen, struct {
			model string
			flag  bool
			typeS string
		}{model, flag, typeS})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(model, "gemini") && flag {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"type":"error","error":{"type":"api_error","message":"GenAI functionCallingConfig cannot enforce Anthropic disable_parallel_tool_use"}}`)
			return
		}
		if gjson.GetBytes(b, "stream").Bool() {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"m\",\"content\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":0}}}\n\n"+
				"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"+
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\n"+
				"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"+
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n"+
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			return
		}
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	t.Cleanup(srv.Close)

	p := provider.Provider{
		ID:        "mix",
		Name:      "Mix",
		Key:       "k",
		Anthropic: srv.URL,
		Models:    []string{"gemini-3.8-flash", "gemini-4-argon", "claude-sonnet-5-5"},
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	s := New()
	h := s.Handler()
	post := func(path, body string, want int) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		if rec.Code != want || want == 500 && !strings.Contains(rec.Body.String(), "disable_parallel_tool_use") {
			t.Fatalf("POST %s -> %d: %s", path, rec.Code, rec.Body.String())
		}
	}

	msgBody := `{"model":"mix/gemini-3.8-flash","max_tokens":16,"tools":[{"name":"echo","input_schema":{"type":"object"}}],"tool_choice":{"type":"auto","disable_parallel_tool_use":true},"messages":[{"role":"user","content":"hi"}]}`
	post("/v1/messages", msgBody, 500)
	post("/v1/messages", msgBody, 500)
	post("/v1/messages", strings.Replace(msgBody, "gemini-3.8-flash", "claude-sonnet-5-5", 1), 200)
	respBody := `{"model":"mix/gemini-4-argon","stream":false,"parallel_tool_calls":false,"tools":[{"type":"function","name":"echo","parameters":{"type":"object"}}],"input":[{"role":"user","content":"hi"}]}`
	post("/v1/responses", respBody, 500)

	mu.Lock()
	defer mu.Unlock()
	models := []string{"gemini-3.8-flash", "gemini-3.8-flash", "claude-sonnet-5-5", "gemini-4-argon"}
	if len(seen) != len(models) {
		t.Fatalf("upstream calls %+v, want %v", seen, models)
	}
	for i, m := range models {
		if seen[i].model != m || !seen[i].flag || seen[i].typeS != "auto" {
			t.Errorf("call %d: %+v, want %s with disable_parallel_tool_use", i, seen[i], m)
		}
	}
}

func TestBridgeEchoedDisableParallelLearnsNothing(t *testing.T) {
	fresh(t)
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		session := mustJSON(map[string]any{"messages": []any{map[string]any{"role": "user", "content": "why did it say GenAI functionCallingConfig cannot enforce Anthropic disable_parallel_tool_use?"}}})
		w.Write(bridgeEchoed("Signed GenAI history contains content outside its Part layout", session))
	}))
	t.Cleanup(srv.Close)
	p := provider.Provider{ID: "bridge-echo", Name: "BridgeEcho", Key: "k", Anthropic: srv.URL, Models: []string{"gemini-3.8-flash"}}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	s := New()
	body := `{"model":"bridge-echo/gemini-3.8-flash","max_tokens":16,"tools":[{"name":"echo","input_schema":{"type":"object"}}],"tool_choice":{"type":"auto","disable_parallel_tool_use":true},"messages":[{"role":"user","content":"hi"}]}`
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body)))
	if rec.Code != 500 || asked.Load() != 1 {
		t.Fatalf("status=%d asked=%d, want 500 asked=1", rec.Code, asked.Load())
	}
}
