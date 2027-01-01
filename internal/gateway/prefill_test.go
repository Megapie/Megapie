package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// The refusals of #1447: OpenCode Go's Claude models over Anthropic
// Messages, and Volcengine's Agent Plan over Responses and Chat. The
// messages are the report's, word for word; the envelopes are each
// vendor's error shape (OpenCode Go's as its 403 for a lapsed plan reads).
const (
	openCodeGoPrefillRefusal = `{"type":"error","error":{"type":"api_error","message":"Upstream request failed: [invalid_request_error] This model does not support assistant message prefill. The conversation must end with a user message."}}`
	volcenginePrefillRefusal = `{"error":{"code":"InvalidParameter","message":"The parameter input[194].role specified in the request are not valid: The last message cannot be from the assistant for a model that does not support prefill","param":"input[194].role","type":"BadRequest"}}`
)

// noPrefill is an upstream whose model refuses a conversation ending with
// the assistant's message, as #1447's do, and answers "OK" to one ending
// with the user's. proto is the API it speaks; cut, when set, severs the
// first reply after "hel" (Anthropic only). Bodies journals each call.
type noPrefill struct {
	proto  provider.Protocol
	refuse string
	cut    bool
	mu     sync.Mutex
	bodies []map[string]any
}

func (f *noPrefill) serve(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	b, _ := io.ReadAll(r.Body)
	json.Unmarshal(b, &body)
	f.mu.Lock()
	call := len(f.bodies)
	f.bodies = append(f.bodies, body)
	f.mu.Unlock()
	field := "messages"
	if f.proto == provider.Responses {
		field = "input"
	}
	items, _ := body[field].([]any)
	last, _ := items[len(items)-1].(map[string]any)
	if last["role"] == "assistant" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, f.refuse)
		return
	}
	switch f.proto {
	case provider.Anthropic:
		if f.cut && call == 0 {
			writeStream(w, []string{anthStart("m", 7), anthText("hel")}, true, "")
			return
		}
		writeStream(w, []string{anthStart("m", 7), anthText("OK"), anthStop(1)}, false, "")
	case provider.Chat:
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":1}}`)
	case provider.Responses:
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"resp_1","object":"response","status":"completed","model":"m","output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"OK","annotations":[]}]}],"usage":{"input_tokens":9,"output_tokens":1,"total_tokens":10}}`)
	}
}

func (f *noPrefill) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bodies)
}

// lastUser is the text of call's last message when it is the user's, ""
// when it isn't.
func (f *noPrefill) lastUser(call int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	field := "messages"
	if f.proto == provider.Responses {
		field = "input"
	}
	items, _ := f.bodies[call][field].([]any)
	last, _ := items[len(items)-1].(map[string]any)
	if last["role"] != "user" {
		return ""
	}
	if s, ok := last["content"].(string); ok {
		return s
	}
	var sb strings.Builder
	parts, _ := last["content"].([]any)
	for _, p := range parts {
		pm, _ := p.(map[string]any)
		s, _ := pm["text"].(string)
		sb.WriteString(s)
	}
	return sb.String()
}

// prefillServer saves a provider speaking only f's API and serves its
// requests with one gateway, which remembers what it learns across them.
func prefillServer(t *testing.T, f *noPrefill) func(path, body string) (int, string) {
	t.Helper()
	fresh(t)
	up := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "up", Name: "UP", Key: "k", Models: []string{"m", "other"}}
	switch f.proto {
	case provider.Anthropic:
		p.Anthropic = up.URL
	case provider.Chat:
		p.Chat = up.URL + "/v1"
	case provider.Responses:
		p.Responses = up.URL + "/v1"
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	return func(path, body string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
}

func (f *noPrefill) checkPrefill(t testing.TB, code int, body string, calls int) {
	t.Helper()
	if code != 400 || f.calls() != calls || f.lastUser(calls-1) != "" || topGet([]byte(body), "error").Get("message").String() != topGet([]byte(f.refuse), "error").Get("message").String() {
		t.Fatalf("status %d, calls %d, want %d unchanged requests: %s", code, f.calls(), calls, body)
	}
}
func TestTrailingAssistantToNoPrefillModel(t *testing.T) {
	f := &noPrefill{proto: provider.Anthropic, refuse: openCodeGoPrefillRefusal}
	post := prefillServer(t, f)
	ask := `{"model":"up/m","stream":false,"input":[
		{"type":"message","role":"user","content":[{"type":"input_text","text":"Reply with exactly: OK"}]},
		{"type":"message","role":"assistant","content":[{"type":"output_text","text":"O"}]}]}`
	code, body := post("/v1/responses", ask)
	f.checkPrefill(t, code, body, 1)
	code, body = post("/v1/chat/completions", `{"model":"up/m","stream":true,"messages":[
		{"role":"user","content":"Reply with exactly: OK"},{"role":"assistant","content":"O"}]}`)
	f.checkPrefill(t, code, body, 2)
	code, body = post("/v1/chat/completions", `{"model":"up/other","messages":[
		{"role":"user","content":"hi"},{"role":"assistant","content":"O"}]}`)
	f.checkPrefill(t, code, body, 3)
}

// An Anthropic client's prefill is its own ask: the refusal reaches it as
// the vendor said it, and nothing is asked in its place.
func TestAnthropicPrefillToNoPrefillModel(t *testing.T) {
	f := &noPrefill{proto: provider.Anthropic, refuse: openCodeGoPrefillRefusal}
	post := prefillServer(t, f)
	code, body := post("/v1/messages", `{"model":"up/m","max_tokens":100,"messages":[
		{"role":"user","content":"Reply with exactly: OK"},{"role":"assistant","content":"O"}]}`)
	if code != 400 || !strings.Contains(body, "does not support assistant message prefill") {
		t.Fatalf("status %d, want the refusal: %s", code, body)
	}
	if f.calls() != 1 {
		t.Fatalf("calls = %d, want the client's own request alone", f.calls())
	}
}

func TestTrailingAssistantRelayedToNoPrefillModel(t *testing.T) {
	for _, c := range []struct {
		proto      provider.Protocol
		path, body string
	}{
		{provider.Responses, "/v1/responses", `{"model":"up/m","input":[
			{"type":"message","role":"user","content":[{"type":"input_text","text":"Reply with exactly: OK"}]},
			{"type":"message","role":"assistant","content":[{"type":"output_text","text":"O"}]}]}`},
		{provider.Chat, "/v1/chat/completions", `{"model":"up/m","messages":[
			{"role":"user","content":"Reply with exactly: OK"},{"role":"assistant","content":"O"}]}`},
	} {
		t.Run(string(c.proto), func(t *testing.T) {
			f := &noPrefill{proto: c.proto, refuse: volcenginePrefillRefusal}
			post := prefillServer(t, f)
			for n := 1; n <= 2; n++ {
				code, body := post(c.path, c.body)
				f.checkPrefill(t, code, body, n)
				if body != f.refuse {
					t.Errorf("changed refusal: %s", body)
				}
			}
		})
	}
}

func TestStreamCutOnNoPrefillModel(t *testing.T) {
	f := &noPrefill{proto: provider.Anthropic, refuse: openCodeGoPrefillRefusal, cut: true}
	post := prefillServer(t, f)
	ask := `{"model":"up/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	code, body := post("/v1/chat/completions", ask)
	if code != 200 || f.calls() != 1 {
		t.Fatalf("status %d after %d calls: %s", code, f.calls(), body)
	}
	if got := chatTextOf(body); got != "hel" {
		t.Fatalf("client's text = %q, want %q", got, "hel")
	}
	if strings.Contains(body, "prefill") || !strings.Contains(body, "UP") {
		t.Fatalf("the reply didn't end with what cut it: %s", body)
	}
	f.cut, f.bodies = true, nil
	code, body = post("/v1/chat/completions", ask)
	if code != 200 || f.calls() != 1 || chatTextOf(body) != "hel" || !strings.Contains(body, "error") {
		t.Fatalf("status %d, calls %d: %s", code, f.calls(), body)
	}
}

func TestGeminiRelayedModelTurnRefusal(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var bodies []map[string]any
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		contents, _ := body["contents"].([]any)
		if len(contents) > 0 {
			last, _ := contents[len(contents)-1].(map[string]any)
			if last["role"] == "model" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, `{"error":{"message":"Requests ending with a model turn are not supported.","code":400}}`)
				return
			}
		}
		const reply = `{"candidates":[{"content":{"role":"model","parts":[{"text":"OK"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":9,"candidatesTokenCount":1}}`
		if strings.Contains(r.URL.Path, "streamGenerateContent") {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: "+reply+"\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, reply)
	}))
	defer up.Close()
	if err := provider.Save(provider.Provider{ID: "up", Name: "UP", Key: "k", Models: []string{"m", "other"}, Gemini: up.URL + "/v1beta"}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	send := func(model, reqBody string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1beta/models/up/"+model+":streamGenerateContent?alt=sse", strings.NewReader(reqBody)))
		return rec.Code, rec.Body.String()
	}

	ask := `{"contents":[{"role":"user","parts":[{"text":"run"}]},{"role":"model","parts":[{"functionCall":{"name":"get_val","args":{}}}]},{"role":"model","parts":[{"functionResponse":{"name":"get_val","response":{"result":"ok"}}},{"text":"note"}]}]}`
	askPlain := `{"contents":[{"role":"user","parts":[{"text":"hi"}]},{"role":"model","parts":[{"text":"partial"}]}]}`
	for i, input := range []string{ask, askPlain} {
		code, resp := send("m", input)
		if code != 400 || resp != `{"error":{"message":"Requests ending with a model turn are not supported.","code":400}}` {
			t.Fatalf("%d: status %d body %s", i, code, resp)
		}
		mu.Lock()
		n := len(bodies)
		var contents any
		if n == i+1 {
			contents = bodies[i]["contents"]
		}
		mu.Unlock()
		var expected map[string]any
		if err := json.Unmarshal([]byte(input), &expected); err != nil {
			t.Fatal(err)
		}
		if n != i+1 || !reflect.DeepEqual(contents, expected["contents"]) {
			t.Fatalf("%d: calls %d, changed contents %v", i, n, contents)
		}
	}

	// 3. Snake-case function_response is also recognized by geminiUserLastBody.
	snake := `{"contents":[{"role":"user","parts":[{"text":"run"}]},{"role":"model","parts":[{"function_call":{"name":"f","args":{}}}]},{"role":"model","parts":[{"function_response":{"name":"f","response":{"ok":true}}}]}]}`
	out, changed := geminiUserLastBody([]byte(snake))
	if !changed {
		t.Fatalf("geminiUserLastBody did not rewrite snake_case function_response: %s", out)
	}
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatal(err)
	}
	cs, _ := parsed["contents"].([]any)
	lastSnake, _ := cs[len(cs)-1].(map[string]any)
	if len(cs) != 3 || lastSnake["role"] != "user" {
		t.Fatalf("snake_case rewritten contents = %v, want 3 turns ending with user function_response", cs)
	}
	// Snake-case function_call at end is NOT rewritten (model's call awaiting answer).
	snakeCall := `{"contents":[{"role":"user","parts":[{"text":"run"}]},{"role":"model","parts":[{"function_call":{"name":"f","args":{}}}]}]}`
	if _, changed := geminiUserLastBody([]byte(snakeCall)); changed {
		t.Fatalf("geminiUserLastBody rewrote trailing snake_case function_call")
	}
}
