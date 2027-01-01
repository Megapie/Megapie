package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// completion_tokens holds the reasoning at OpenAI and Copilot, and leaves it
// out at xAI and on Vertex AI, which charge it as output all the same. The
// vendor's own total says which: every count here is a vendor's, xAI's from
// its API reference
// (https://docs.grok.com/developers/rest-api-reference/inference/chat-completions.md),
// Vertex AI's as recorded in testdata/vertex_openai_thoughts.sse.
func TestReasoningBesideCompletionTokensIsOutput(t *testing.T) {
	for _, v := range []struct {
		name, usage    string
		out, reasoning int
	}{
		{"xAI", `{"prompt_tokens":32,"completion_tokens":9,"total_tokens":135,"completion_tokens_details":{"reasoning_tokens":94}}`, 9 + 94, 94},
		{"Vertex AI", `{"prompt_tokens":1,"completion_tokens":16,"total_tokens":236,"completion_tokens_details":{"reasoning_tokens":219}}`, 16 + 219, 219},
		{"no total, and more than completion_tokens", `{"prompt_tokens":1,"completion_tokens":16,"completion_tokens_details":{"reasoning_tokens":219}}`, 16 + 219, 219},
		{"OpenAI", `{"prompt_tokens":1200,"completion_tokens":320,"total_tokens":1520,"completion_tokens_details":{"reasoning_tokens":300}}`, 320, 300},
		{"Copilot", `{"prompt_tokens":107,"completion_tokens":88,"total_tokens":195,"reasoning_tokens":48}`, 88, 48},
	} {
		for _, client := range []provider.Protocol{provider.Chat, provider.Anthropic} {
			for _, stream := range []bool{false, true} {
				t.Run(v.name+", "+string(client)+map[bool]string{true: " streamed", false: " whole"}[stream], func(t *testing.T) {
					wholeVendor(t, provider.Chat, func(w http.ResponseWriter, _ int32) {
						if stream {
							w.Header().Set("Content-Type", "text/event-stream")
							io.WriteString(w, chatDeltaEvent(`{"role":"assistant","content":"303"}`)+
								sseOf("", `{"id":"c","object":"chat.completion.chunk","model":"m1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)+
								sseOf("", `{"id":"c","object":"chat.completion.chunk","model":"m1","choices":[],"usage":`+v.usage+`}`)+sseOf("", "[DONE]"))
							return
						}
						w.Header().Set("Content-Type", "application/json")
						io.WriteString(w, `{"id":"c","object":"chat.completion","model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"303"},"finish_reason":"stop"}],"usage":`+v.usage+`}`)
					})
					ask := wholeAsks[client]
					if stream {
						ask = streamedAsk(client)
					}
					code, body := post(t, ask.path, ask.body)
					if code != 200 || !strings.Contains(body, "303") {
						t.Fatalf("%d: %s", code, body)
					}
					recs := usage.Load(time.Time{})
					if len(recs) != 1 || recs[0].Output != v.out || recs[0].Reasoning != v.reasoning {
						t.Errorf("the vendor counted %s; booked %+v, want %d out, %d of it reasoning", v.usage, recs, v.out, v.reasoning)
					}
					if client == provider.Anthropic && !stream && gjson.Get(body, "usage.output_tokens").Int() != int64(v.out) {
						t.Errorf("the vendor counted %s; the client is told %s", v.usage, body)
					}
				})
			}
		}
	}
}

// What is booked is what is paid for, on Vertex AI's own stream too, and
// nothing is added for a total with more in it that isn't said to be
// reasoning.
func TestReasoningCountedBesideCompletionIsOutput(t *testing.T) {
	fresh(t)
	os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o755)
	// $1 a token out and nothing else, so a cost is the tokens paid for
	os.WriteFile(catalog.CachePath(), []byte(`{"xai":{"id":"xai","models":{"grok-x":{"id":"grok-x","cost":{"input":0,"output":1000000}}}}}`), 0o644)
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	vertex, err := os.ReadFile("testdata/vertex_openai_thoughts.sse")
	if err != nil {
		t.Fatal(err)
	}
	said := "" // the vendor's usage, or its whole stream
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		choice := `"id":"c","model":"grok-x","choices":[{"index":0,"finish_reason":"stop",`
		switch {
		case strings.HasPrefix(said, "data: "):
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, said)
		case strings.Contains(string(body), `"stream":true`):
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, `data: {"object":"chat.completion.chunk",`+choice+`"delta":{"role":"assistant","content":"101"}}]}`+"\n\n"+
				`data: {"object":"chat.completion.chunk","id":"c","model":"grok-x","choices":[],"usage":`+said+"}\n\ndata: [DONE]\n\n")
		default:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"object":"chat.completion",`+choice+`"message":{"role":"assistant","content":"101"}}],"usage":`+said+`}`)
		}
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "xai", Name: "xAI", Key: "k", Models: []string{"grok-x"}, Chat: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	for _, c := range []struct {
		name, usage string
		out         int
	}{
		// docs.x.ai's example of a reply: 32 + 9 + 94 = 135
		{"xAI", `{"prompt_tokens":32,"completion_tokens":9,"total_tokens":135,"prompt_tokens_details":{"text_tokens":32,"audio_tokens":0,"image_tokens":0,"cached_tokens":6},"completion_tokens_details":{"reasoning_tokens":94,"audio_tokens":0,"accepted_prediction_tokens":0,"rejected_prediction_tokens":0}}`, 9 + 94},
		// as Vertex AI answered: 1 + 16 + 219 = 236
		{"Vertex AI", string(vertex), 16 + 219},
		// the same thinking as OpenAI counts it: 32 + 103 = 135
		{"OpenAI", `{"prompt_tokens":32,"completion_tokens":103,"total_tokens":135,"completion_tokens_details":{"reasoning_tokens":94}}`, 103},
		// Google AI Studio's, 162,508 more in total than it says of: more than
		// the model can write, so not all output
		{"AI Studio", `{"prompt_tokens":2049,"completion_tokens":1110,"total_tokens":165667}`, 1110},
		// a relay in Anthropic's names, its cache in the total alone:
		// 12 + 300 + 40 + 7 = 359
		{"a relay of Claude", `{"prompt_tokens":12,"completion_tokens":7,"total_tokens":359,"cache_read_input_tokens":300,"cache_creation_input_tokens":40,"completion_tokens_details":{"reasoning_tokens":5}}`, 7},
	} {
		for _, ask := range []struct{ how, path, body string }{
			{"whole", "/v1/chat/completions", `{"model":"xai/grok-x","messages":[{"role":"user","content":"hi"}]}`},
			{"streamed", "/v1/chat/completions", `{"model":"xai/grok-x","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`},
			{"to Claude Code", "/v1/messages", `{"model":"xai/grok-x","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		} {
			if said = c.usage; strings.HasPrefix(said, "data: ") && ask.how == "whole" {
				continue
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("POST", ask.path, strings.NewReader(ask.body)))
			if w.Code != 200 {
				t.Fatalf("%s, %s: %d %s", c.name, ask.how, w.Code, w.Body)
			}
			if r := usage.LedgerOf(usage.All, usage.Filter{}).Rows[0]; r.Output != c.out || r.Cost != float64(c.out) {
				t.Errorf("%s, %s: %d output tokens, %.0f of them paid for; want %d", c.name, ask.how, r.Output, r.Cost, c.out)
			}
		}
	}
}
