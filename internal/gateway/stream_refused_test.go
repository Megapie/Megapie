package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// A member that rejects a non-streaming request returns that 400. The
// gateway does not replay it streamed, and the next member is not asked.
func TestStreamOnlyGroupNonStreaming(t *testing.T) {
	reset := func(t *testing.T) {
		t.Helper()
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("XDG_CACHE_HOME", t.TempDir())
		restingUntil.Lock()
		restingUntil.m = map[string]time.Time{}
		restingUntil.Unlock()
	}

	t.Run("stream-only member held whole returns its 400", func(t *testing.T) {
		reset(t)
		var firstWhole, secondWhole atomic.Int32
		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if gjson.GetBytes(b, "stream").Bool() {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"from-first-stream\"}}]}\n\ndata: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
				return
			}
			firstWhole.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"当前渠道仅支持流式输出","type":"invalid_request_error"}}`)
		}))
		defer first.Close()

		second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			secondWhole.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"2","object":"chat.completion","model":"gpt-6.3-astra","choices":[{"index":0,"message":{"role":"assistant","content":"from-second-whole"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
		}))
		defer second.Close()

		for _, p := range []provider.Provider{
			{ID: "p1", Name: "StreamOnly", Chat: first.URL + "/v1", Key: "k1", Models: []string{"gpt-6.3-astra"}, StreamOff: true},
			{ID: "p2", Name: "WholeOK", Chat: second.URL + "/v1", Key: "k2", Models: []string{"gpt-6.3-astra"}},
		} {
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
		}
		orderedTestGroup(t, "gpt-6.3-astra", "p1/gpt-6.3-astra", "p2/gpt-6.3-astra")

		s := New()
		code, body := postTo(t, s, "/v1/chat/completions", `{"model":"auto/gpt-6.3-astra","stream":false,"messages":[{"role":"user","content":"hi"}]}`)
		if code != http.StatusBadRequest || !strings.Contains(body, "当前渠道仅支持流式输出") || strings.Contains(body, "from-second-whole") {
			t.Fatalf("stream=false: %d %s", code, body)
		}
		if firstWhole.Load() != 1 || secondWhole.Load() != 0 {
			t.Fatalf("expected p1(whole)=1 p2(whole)=0, got %d and %d", firstWhole.Load(), secondWhole.Load())
		}
		// 2. p1 was NOT rested: restingUntil has no active rest for p1.
		restingUntil.Lock()
		_, rested := restingUntil.m["p1"]
		restingUntil.Unlock()
		if rested {
			t.Fatalf("p1 was unexpectedly rested after stream-only 400")
		}
	})

	t.Run("default provider returns the stream-only 400", func(t *testing.T) {
		reset(t)
		var wholeCalls, streamCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if !gjson.GetBytes(b, "stream").Bool() {
				wholeCalls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"message":"该供应商不支持非流式请求","type":"invalid_request_error"}}`)
				return
			}
			streamCalls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"upgraded-ok\"}}]}\n\ndata: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		}))
		defer srv.Close()

		if err := provider.Save(provider.Provider{
			ID: "p1", Name: "StreamOnly", Chat: srv.URL + "/v1", Key: "k1", Models: []string{"gpt-6.3-astra"},
		}); err != nil {
			t.Fatal(err)
		}
		s := New()
		code, body := postTo(t, s, "/v1/chat/completions", `{"model":"p1/gpt-6.3-astra","stream":false,"messages":[{"role":"user","content":"hi"}]}`)
		if code != http.StatusBadRequest || !strings.Contains(body, "该供应商不支持非流式请求") || strings.Contains(body, "upgraded-ok") {
			t.Fatalf("non-stream: %d %s", code, body)
		}
		if wholeCalls.Load() != 1 || streamCalls.Load() != 0 {
			t.Fatalf("expected 1 whole and no stream, got %d and %d", wholeCalls.Load(), streamCalls.Load())
		}
	})
}
