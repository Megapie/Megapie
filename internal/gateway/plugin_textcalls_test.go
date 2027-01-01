package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestPluginTextWrittenCall(t *testing.T) {
	// as the screenshot had it: Hermes' block, closed with DeepSeek's tags
	text := "<tool_call>{\"name\":\"bash\",\"arguments\":{\"command\":\"cd /e/Project && echo \\\"### $spec\\\"; done\"}}</｜DSML｜parameter>\n</｜DSML｜invoke"
	pid := besideFake(t, "trae-cn", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, part := range []string{text[:40], text[40:]} {
			b, _ := json.Marshal(map[string]any{"id": "c1", "object": "chat.completion.chunk", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": part}, "finish_reason": nil}}})
			io.WriteString(w, "data: "+string(b)+"\n\n")
		}
		io.WriteString(w, `data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	h := New().Handler()
	model := pid + "/fake-1"
	tool := `{"type":"function","function":{"name":"bash","parameters":{"type":"object","properties":{"command":{"type":"string"}}}}}`

	t.Run("chat", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","stream":true,"tools":[`+tool+`],"messages":[{"role":"user","content":"go on"}]}`))
		req.Header.Set("Authorization", "Bearer MegaPie")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got, calls := clientGiven(provider.Chat, rec.Body.String()); rec.Code != 200 || got != text || len(calls) != 0 {
			t.Fatalf("%d, calls %v, text %q, want %q", rec.Code, calls, got, text)
		}
	})
	t.Run("chat whole", func(t *testing.T) {
		// asked for one body (#1845): a plugin is asked streamed and the
		// reply given whole, its text read the same way
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","stream":false,"tools":[`+tool+`],"messages":[{"role":"user","content":"go on"}]}`))
		req.Header.Set("Authorization", "Bearer MegaPie")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got, calls := clientGiven(provider.Chat, rec.Body.String()); rec.Code != 200 || got != text || len(calls) != 0 {
			t.Fatalf("%d, calls %v, text %q, want %q", rec.Code, calls, got, text)
		}
	})
	t.Run("messages", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/v1/messages", bytes.NewReader([]byte(`{"model":"`+model+`","stream":true,"max_tokens":100,"tools":[{"name":"bash","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"go on"}]}`)))
		req.Header.Set("x-api-key", "magpie")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got, calls := clientGiven(provider.Anthropic, rec.Body.String()); rec.Code != 200 || got != text || len(calls) != 0 {
			t.Fatalf("%d, calls %v, text %q, want %q", rec.Code, calls, got, text)
		}
	})
}
