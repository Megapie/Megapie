package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// copilotTemperatureRefusal is the reporter's error, word for word
// (plugins#2053, AlanWu-lab's app.log: "Copilot: Unsupported parameter:
// 'temperature' is not supported with this model."), in the envelope
// Copilot's API gives an error in.
const copilotTemperatureRefusal = `{"error":{"message":"Unsupported parameter: 'temperature' is not supported with this model."}}`

func TestCopilotAutoTemperatureRefused(t *testing.T) {
	const models = `{"data":[
	  {"id":"gpt-5-mini","name":"GPT-5 mini","model_picker_enabled":true,"policy":{"state":"enabled"},"supported_endpoints":["/chat/completions","/responses"],"capabilities":{"type":"chat","supports":{"reasoning_effort":["none","low","medium","high"]}}},
	  {"id":"claude-sonnet-4.5","name":"Claude Sonnet 4.5","model_picker_enabled":true,"policy":{"state":"enabled"},"supported_endpoints":["/chat/completions"],"capabilities":{"type":"chat"}}]}`
	for _, tt := range []struct {
		name, path, body string
	}{
		{"chat", "/v1/chat/completions", `{"model":"copilot/auto","stream":true,"temperature":0.2,"messages":[{"role":"user","content":"hi"}]}`},
		{"chat-whole", "/v1/chat/completions", `{"model":"copilot/auto","temperature":0.2,"messages":[{"role":"user","content":"hi"}]}`},
		{"responses", "/v1/responses", `{"model":"copilot/auto","stream":true,"temperature":0.2,"input":"hi"}`},
		{"messages", "/v1/messages", `{"model":"copilot/auto","max_tokens":100,"stream":true,"temperature":0.2,"messages":[{"role":"user","content":"hi"}]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var asked []string // "<model> <temperature sent>"
			copilotFake(t, "gho_temp2053"+tt.name, func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				defer mu.Unlock()
				switch r.URL.Path {
				case "/models":
					io.WriteString(w, models)
					return
				case "/auto":
					w.WriteHeader(404)
					return
				case "/models/session":
					io.WriteString(w, `{"session_token":"auto-tok","selected_model":"gpt-5-mini","available_models":["gpt-5-mini"],"expires_at":`+
						mustString(time.Now().Add(time.Hour).Unix())+`}`)
					return
				}
				var q map[string]json.RawMessage
				json.Unmarshal(b, &q)
				_, temp := q["temperature"]
				model := modelOf(b)
				asked = append(asked, model+" "+map[bool]string{true: "temperature", false: "none"}[temp])
				if model == "gpt-5-mini" && temp {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(400)
					io.WriteString(w, copilotTemperatureRefusal)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if r.URL.Path == "/responses" {
					io.WriteString(w, sse(
						`data: {"type":"response.created","response":{"id":"r1","model":"`+model+`"}}`,
						`data: {"type":"response.output_text.delta","delta":"hello"}`,
						`data: {"type":"response.completed","response":{"id":"r1","model":"`+model+`","usage":{"input_tokens":3,"output_tokens":3}}}`))
					return
				}
				io.WriteString(w, sse(
					`data: {"id":"c1","model":"`+model+`","choices":[{"index":0,"delta":{"content":"hello"}}]}`,
					`data: {"id":"c1","model":"`+model+`","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":3}}`,
					`data: [DONE]`))
			})
			// the list read, as it is once magpie has run: gpt-5-mini can
			// turn reasoning off, so a turn naming no effort isn't known
			// to reason and goes as asked until it is turned away
			if p, err := provider.Find("copilot"); err != nil {
				t.Fatal(err)
			} else if _, err := p.Fetch(context.Background()); err != nil {
				t.Fatal(err)
			}
			s := New()
			ask := func(path, body string) (int, string) {
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
				return rec.Code, rec.Body.String()
			}
			took := func() []string {
				mu.Lock()
				defer mu.Unlock()
				out := asked
				asked = nil
				return out
			}
			for turn := range 2 {
				code, reply := ask(tt.path, tt.body)
				checkReply(t, code, reply, 400, "temperature")
				if got := strings.Join(took(), "|"); got != "gpt-5-mini temperature" {
					t.Fatalf("turn %d: Copilot got %q", turn+1, got)
				}
			}
			// the provider's other models still take it
			claude := strings.Replace(tt.body, "copilot/auto", "copilot/claude-sonnet-4.5", 1)
			code, reply := ask(tt.path, claude)
			if code != 200 {
				t.Fatalf("Claude: %d %s", code, reply)
			}
			if got := took(); len(got) != 1 || got[0] != "claude-sonnet-4.5 temperature" {
				t.Errorf("Claude was asked %q, want once with temperature", got)
			}
		})
	}
}

func TestPluginModelTurnsTemperatureAwayByName(t *testing.T) {
	t.Setenv("FAKE_OFF", "1")
	var mu sync.Mutex
	var asked []string // "<model> <temperature sent>"
	pid := besideFake(t, "opencode-zen-free", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var q map[string]json.RawMessage
		json.Unmarshal(b, &q)
		_, temp := q["temperature"]
		model := modelOf(b)
		mu.Lock()
		asked = append(asked, model+" "+map[bool]string{true: "temperature", false: "none"}[temp])
		mu.Unlock()
		if model == "fake-1" && temp {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			io.WriteString(w, copilotTemperatureRefusal)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}`,
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`data: [DONE]`))
	}))
	h := New().Handler()
	ask := func(path, body string) (int, string) {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer MegaPie")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	took := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := asked
		asked = nil
		return out
	}
	chat := `{"model":"` + pid + `/fake-1","stream":true,"temperature":0.2,"messages":[{"role":"user","content":"hi"}]}`
	if code, reply := ask("/v1/chat/completions", chat); code != 400 || reply != copilotTemperatureRefusal {
		t.Fatalf("first request: %d %s (asked %q)", code, reply, took())
	}
	if got := strings.Join(took(), "|"); got != "fake-1 temperature" {
		t.Errorf("first request asked %q, want once with temperature", got)
	}
	msgs := `{"model":"` + pid + `/fake-1","max_tokens":100,"stream":true,"temperature":0.2,"messages":[{"role":"user","content":"hi"}]}`
	if code, reply := ask("/v1/messages", msgs); code != 400 || !strings.Contains(reply, "temperature") {
		t.Fatalf("translated request: %d %s", code, reply)
	}
	if got := strings.Join(took(), "|"); got != "fake-1 temperature" {
		t.Errorf("translated request asked %q, want once with temperature", got)
	}
	other := strings.Replace(chat, "/fake-1", "/fake-on", 1)
	if code, reply := ask("/v1/chat/completions", other); code != 200 {
		t.Fatalf("other model: %d %s", code, reply)
	}
	if got := took(); len(got) != 1 || got[0] != "fake-on temperature" {
		t.Errorf("the plugin's other model was asked %q, want once with temperature", got)
	}
}
