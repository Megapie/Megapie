package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// strictRefusal is #1980's refusal ("Unsupported Chat Completions API
// field: tools[0].***.strict", the segment masked in the report), in
// OpenAI's error shape; strictRefusalResponses is the same validator's on
// Responses, where a tool's strict sits at tools[0].strict.
const (
	strictRefusal          = `{"error":{"message":"Unsupported Chat Completions API field: tools[0].function.strict","type":"invalid_request_error"}}`
	strictRefusalResponses = `{"error":{"message":"Unsupported Responses API field: tools[0].strict","type":"invalid_request_error"}}`
)

// toolsHaveStrict reports whether any function tool of a Chat or Responses
// body carries strict.
func toolsHaveStrict(q map[string]any) bool {
	tools, _ := q["tools"].([]any)
	for _, t := range tools {
		tm, _ := t.(map[string]any)
		if fn, ok := tm["function"].(map[string]any); ok {
			tm = fn
		}
		if _, ok := tm["strict"]; ok {
			return true
		}
	}
	return false
}

// OpenCode 2.0.25 offers every tool with "strict": false, on Chat through
// @ai-sdk/openai-compatible (magpie's provider for it) and on Responses
// through @ai-sdk/openai (the fixtures are its requests, recorded against
// a fake upstream).
func TestToolStrictRefusalKeepsTheSchema(t *testing.T) {
	for name, c := range map[string]struct{ fixture, path, refusal string }{
		"OpenCode on Chat":      {"testdata/opencode2_chat_tools.json", "/v1/chat/completions", strictRefusal},
		"OpenCode on Responses": {"testdata/opencode2_responses_tools.json", "/v1/responses", strictRefusalResponses},
	} {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(c.fixture)
			if err != nil {
				t.Fatal(err)
			}
			var q map[string]any
			if err := json.Unmarshal(raw, &q); err != nil {
				t.Fatal(err)
			}
			if !toolsHaveStrict(q) {
				t.Fatal("fixture has no strict")
			}
			fresh(t)
			var mu sync.Mutex
			var refusing, taking []map[string]any
			strict := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				var q map[string]any
				json.Unmarshal(b, &q)
				mu.Lock()
				refusing = append(refusing, q)
				mu.Unlock()
				if toolsHaveStrict(q) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(400)
					io.WriteString(w, c.refusal)
					return
				}
				answer(w, r)
			}))
			t.Cleanup(strict.Close)
			lax := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				var q map[string]any
				json.Unmarshal(b, &q)
				mu.Lock()
				taking = append(taking, q)
				mu.Unlock()
				answer(w, r)
			}))
			t.Cleanup(lax.Close)
			for _, p := range []provider.Provider{
				{ID: "custom-provider", Name: "custom-provider", Key: "k", Models: []string{"m1"}},
				{ID: "lax", Name: "Lax", Key: "k", Models: []string{"m1"}},
			} {
				url := strict.URL + "/v1"
				if p.ID == "lax" {
					url = lax.URL + "/v1"
				}
				if c.path == "/v1/responses" {
					p.Responses = url
				} else {
					p.Chat = url
				}
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			s := New()
			ask := func(model string) *httptest.ResponseRecorder {
				q["model"] = model
				b, _ := json.Marshal(q)
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", c.path, strings.NewReader(string(b))))
				return rec
			}
			var rec *httptest.ResponseRecorder
			for turn := range 2 {
				rec = ask("custom-provider/m1")
				if rec.Code != 400 || rec.Body.String() != c.refusal || len(refusing) != turn+1 || !toolsHaveStrict(refusing[turn]) {
					t.Fatalf("turn %d: %d %s, requests %d", turn, rec.Code, rec.Body, len(refusing))
				}
				if tools, _ := refusing[turn]["tools"].([]any); len(tools) != 12 {
					t.Fatalf("sent %d tools", len(tools))
				}
			}
			if rec = ask("lax/m1"); rec.Code != 200 || len(taking) != 1 || !toolsHaveStrict(taking[0]) {
				t.Fatalf("lax: %d, asked %d times", rec.Code, len(taking))
			}
		})
	}
}
