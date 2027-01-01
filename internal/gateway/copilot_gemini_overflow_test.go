package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// copilotBare is Copilot's answer to a Gemini conversation past the
// model's input limit, as it came on a pi session on gemini-4-neon at an
// estimate of 842,667 tokens (window 983,040): a 400 with nothing else.
const copilotBare = `{"error":{"message":"invalid request body","code":"invalid_request_body"}}`

func TestCopilotGeminiBare400PreservesTheVendorsMessage(t *testing.T) {
	for _, c := range []struct {
		name  string
		words int
	}{
		{"past the window", 2000}, // about 2500 tokens of a 2000 window
		{"near the window", 1400}, // about 1750 tokens, 0.875 of it
		{"small", 10},
	} {
		t.Run(c.name, func(t *testing.T) {
			var sent []string
			var calls atomic.Int32
			copilotTurnFake(t, map[string]string{"gemini-3.8-flash": `["/chat/completions"]`}, nil,
				func(m string, b []byte) bool { calls.Add(1); return true }, "invalid request body", http.StatusBadRequest, &sent)
			// the window, as the user sets one on the Providers page (the
			// fake's model list gives none)
			var p *provider.Provider
			for _, e := range provider.Served() {
				if e.ID == "copilot/gemini-3.8-flash" {
					p = e.Provider
				}
			}
			if p == nil {
				t.Fatal("Copilot serves no gemini-3.8-flash")
			}
			if err := provider.SetContext(*p, "gemini-3.8-flash", 2000); err != nil {
				t.Fatal(err)
			}
			text := strings.Repeat("word ", c.words)
			req := `{"model":"copilot/gemini-3.8-flash","stream":true,"messages":[{"role":"user","content":"` + text + `"}]}`
			rec := httptest.NewRecorder()
			New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(req)))
			body := rec.Body.String()
			if rec.Code != 400 || overflowTold(body) {
				t.Fatalf("changed refusal: %d %s", rec.Code, body)
			}
			if !strings.Contains(body, "invalid request body") {
				t.Fatalf("the vendor's words are gone: %s", body)
			}
			if calls.Load() != 1 {
				t.Fatalf("Copilot was asked %d times", calls.Load())
			}
		})
	}
}
