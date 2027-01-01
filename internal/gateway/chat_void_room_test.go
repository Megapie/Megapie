package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// voidRelay is a relay that cuts a reply naming no max_tokens, or one
// under 32768, at 8192 tokens of reasoning, as a relay's Gemini default
// did, and answers one with room. It records each request's max_tokens
// (0: none named).
type voidRelay struct {
	mu       sync.Mutex
	asked    []int64
	srv      *httptest.Server
	noFigure bool // the refusal names no limit
}

func newVoidRelay(t *testing.T, refuseOver int64) *voidRelay {
	v := &voidRelay{}
	v.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		n := gjson.GetBytes(b, "max_tokens").Int()
		if n == 0 {
			n = gjson.GetBytes(b, "max_completion_tokens").Int()
		}
		v.mu.Lock()
		v.asked = append(v.asked, n)
		v.mu.Unlock()
		if refuseOver > 0 && n > refuseOver {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			v.mu.Lock()
			noFigure := v.noFigure
			v.mu.Unlock()
			if noFigure {
				io.WriteString(w, `{"error":{"message":"max_tokens is more than this model takes","type":"invalid_request_error"}}`)
				return
			}
			io.WriteString(w, `{"error":{"message":"max_tokens must be at most 16384","type":"invalid_request_error"}}`)
			return
		}
		void := n < 32768
		stream := gjson.GetBytes(b, "stream").Bool()
		if !stream {
			w.Header().Set("Content-Type", "application/json")
			if void {
				io.WriteString(w, `{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"","reasoning_content":"thinking"},"finish_reason":"length"}],"usage":{"prompt_tokens":10,"completion_tokens":8192,"completion_tokens_details":{"reasoning_tokens":8192}}}`)
				return
			}
			io.WriteString(w, `{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"subagent done"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":12000,"completion_tokens_details":{"reasoning_tokens":11990}}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if void {
			io.WriteString(w, sse(
				`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"thinking"}}]}`,
				`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"length"}],"usage":{"prompt_tokens":10,"completion_tokens":8192,"completion_tokens_details":{"reasoning_tokens":8192}}}`,
				`data: [DONE]`))
			return
		}
		io.WriteString(w, sse(
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"thinking"}}]}`,
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"subagent done"}}]}`,
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":12000,"completion_tokens_details":{"reasoning_tokens":11990}}}`,
			`data: [DONE]`))
	}))
	t.Cleanup(v.srv.Close)
	return v
}

func (v *voidRelay) take() []int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	a := v.asked
	v.asked = nil
	return a
}

func TestVoidAtDefaultKeepsTheClientLimit(t *testing.T) {
	for _, a := range []struct{ name, path, body string }{
		// Hermes's subagent: chat_completions, streamed, no max_tokens
		{"relay streamed", "/v1/chat/completions", `{"model":"rl/gemini-4-hydrogen","stream":true,"messages":[{"role":"user","content":"do the task"}]}`},
		{"relay whole", "/v1/chat/completions", `{"model":"rl/gemini-4-hydrogen","messages":[{"role":"user","content":"do the task"}]}`},
		// Codex names no max_output_tokens
		{"responses", "/v1/responses", `{"model":"rl/gemini-4-hydrogen","stream":true,"input":"do the task"}`},
		{"responses whole", "/v1/responses", `{"model":"rl/gemini-4-hydrogen","input":"do the task"}`},
	} {
		t.Run(a.name, func(t *testing.T) {
			fresh(t)
			v := newVoidRelay(t, 0)
			if err := provider.Save(provider.Provider{ID: "rl", Name: "Relay", Key: "k", Models: []string{"gemini-4-hydrogen"}, Chat: v.srv.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
			h := New()
			for range 2 {
				code, body := postTo(t, h, a.path, a.body)
				want := 502
				if strings.Contains(a.body, `"stream":true`) {
					want = 200
				}
				if asked := v.take(); code != want || len(asked) != 1 || asked[0] != 0 || !strings.Contains(body, cutVoidWords) || strings.Contains(body, "subagent done") {
					t.Fatalf("unspecified limit: %d after asks %v: %s", code, asked, body)
				}
			}
		})
	}
}

func TestVoidAndLimitRefusalKeepTheNextRequestIntact(t *testing.T) {
	for _, noFigure := range []bool{false, true} {
		fresh(t)
		v := newVoidRelay(t, 16384)
		v.noFigure = noFigure
		if err := provider.Save(provider.Provider{ID: "rl", Name: "Relay", Key: "k", Models: []string{"gemini-4-hydrogen"}, Chat: v.srv.URL + "/v1"}); err != nil {
			t.Fatal(err)
		}
		s := New()
		for _, n := range []int{0, 32768, 0, 16384} {
			params := ""
			if n > 0 {
				params = fmt.Sprintf(`,"max_tokens":%d`, n)
			}
			code, body := postTo(t, s, "/v1/chat/completions", `{"model":"rl/gemini-4-hydrogen","stream":true,"messages":[{"role":"user","content":"hi"}]`+params+`}`)
			if asks := v.take(); len(asks) != 1 || asks[0] != int64(n) {
				t.Fatalf("client limit %d sent as %v", n, asks)
			}
			if n == 32768 {
				msg := "max_tokens must be at most 16384"
				if noFigure {
					msg = "max_tokens is more than this model takes"
				}
				if code != 400 || body != `{"error":{"message":"`+msg+`","type":"invalid_request_error"}}` {
					t.Fatalf("limit: %d %q", code, body)
				}
			} else if code != 200 || !strings.Contains(body, cutVoidWords) || strings.Count(body, "[DONE]") != 1 {
				t.Fatalf("limit %d: %d %q", n, code, body)
			}
		}
	}
}
func TestVoidDoesNotPreventClientAskingForMore(t *testing.T) {
	fresh(t)
	v := newVoidRelay(t, 0)
	if err := provider.Save(provider.Provider{ID: "rl", Name: "Relay", Key: "k", Models: []string{"gemini-4-hydrogen"}, Chat: v.srv.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	s := New()
	for _, n := range []int64{8192, 32768, 8192} {
		code, body := postTo(t, s, "/v1/chat/completions", fmt.Sprintf(`{"model":"rl/gemini-4-hydrogen","max_tokens":%d,"messages":[{"role":"user","content":"hi"}]}`, n))
		if asks := v.take(); len(asks) != 1 || asks[0] != n {
			t.Fatalf("client asked %d upstream %v", n, asks)
		}
		if n == 32768 {
			if code != 200 || !strings.Contains(body, "subagent done") {
				t.Fatalf("explicit increase: %d %q", code, body)
			}
		} else if code != 502 || !strings.Contains(body, cutVoidWords) {
			t.Fatalf("short: %d %q", code, body)
		}
	}
}
