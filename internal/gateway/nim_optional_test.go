package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

func TestNIMUnsupportedThinkingKeepsEffort(t *testing.T) {
	for _, effort := range []string{"high", "max"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", effort, stream), func(t *testing.T) {
				fresh(t)
				for _, id := range []string{"nim", "other"} {
					if err := provider.Save(provider.Provider{ID: id, Name: id, Preset: "nvidia", Key: "fixture-" + id, Chat: "https://integrate.api.nvidia.com/v1", Models: []string{"deepseek-ai/deepseek-v4.1-flash"}}); err != nil {
						t.Fatal(err)
					}
				}
				var sent [][]byte
				s := New()
				s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if r.URL.Host != "integrate.api.nvidia.com" || r.URL.Path != "/v1/chat/completions" {
						t.Errorf("reached %s, want configured Chat endpoint", r.URL)
					}
					body, err := io.ReadAll(r.Body)
					if err != nil {
						return nil, err
					}
					sent = append(sent, body)
					rec := httptest.NewRecorder()
					rec.Header().Set("Content-Type", "application/json")
					if r.Header.Get("Authorization") == "Bearer fixture-nim" && gjson.GetBytes(body, "enable_thinking").Exists() {
						rec.WriteHeader(http.StatusBadRequest)
						io.WriteString(rec, "{\"error\":{\"message\":\"Validation: Unsupported parameter(s): `enable_thinking`\",\"type\":\"invalid_request_error\"}}")
					} else if gjson.GetBytes(body, "stream").Bool() {
						rec.Header().Set("Content-Type", "text/event-stream")
						io.WriteString(rec, optionalFieldReply(provider.Chat))
					} else {
						io.WriteString(rec, `{"id":"c1","object":"chat.completion","model":"deepseek-ai/deepseek-v4.1-flash","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":1}}`)
					}
					return rec.Result(), nil
				})}
				request := fmt.Sprintf(`{"model":"nim/deepseek-ai/deepseek-v4.1-flash","reasoning_effort":%q,"enable_thinking":true,"thinking":{"type":"enabled"},"metadata":{"session":"fixture"},"stream":%t,"messages":[{"role":"user","content":"hi"}]}`, effort, stream)
				for turn := range 2 {
					sent = nil
					rec := httptest.NewRecorder()
					s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(request)))
					if rec.Code != 400 || !strings.Contains(rec.Body.String(), "enable_thinking") || len(sent) != 1 {
						t.Fatalf("turn %d: status %d after %d calls, want 400 after one: %s", turn+1, rec.Code, len(sent), rec.Body)
					}
					last := sent[len(sent)-1]
					if !gjson.GetBytes(last, "enable_thinking").Bool() || gjson.GetBytes(last, "reasoning_effort").String() != effort || gjson.GetBytes(last, "thinking.type").String() != "enabled" || gjson.GetBytes(last, "metadata.session").String() != "fixture" {
						t.Errorf("turn %d changed a request field: %s", turn+1, last)
					}
				}
				sent = nil
				other := strings.Replace(request, `"model":"nim/`, `"model":"other/`, 1)
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(other)))
				if rec.Code != http.StatusOK || len(sent) != 1 || !gjson.GetBytes(sent[0], "enable_thinking").Bool() {
					t.Errorf("another provider lost the switch: status %d after %d calls", rec.Code, len(sent))
				}
			})
		}
	}
}
