package gateway

import (
	"github.com/yetone/magpie/internal/provider/providertest"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func TestEndpointRefusalDoesNotReplayAndExplicitResponsesTimesHiddenReasoning(t *testing.T) {
	fresh(t)
	summary := &paced{events: []string{
		`data: {"type":"response.created","response":{"id":"r1","status":"in_progress","output":[]}}`,
		`~data: {"type":"response.reasoning_summary_text.delta","delta":"first summary"}`,
		`~data: {"type":"response.reasoning_summary_text.delta","delta":"second summary"}`,
		`~data: {"type":"response.reasoning_summary_text.delta","delta":"third summary"}`,
		`data: {"type":"response.output_item.added","item":{"type":"function_call","call_id":"c1","name":"check"}}`,
		`data: {"type":"response.function_call_arguments.delta","delta":"{}"}`,
		`data: {"type":"response.completed","response":{"id":"r1","status":"completed","output":[],"usage":{"input_tokens":5,"output_tokens":1500}}}`,
	}, gap: 150 * time.Millisecond}
	var chats, responses atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			chats.Add(1)
			io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"model \"m1\" is not accessible via the /chat/completions endpoint","code":"unsupported_api_for_model"}}`)
			return
		}
		responses.Add(1)
		summary.ServeHTTP(w, r)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Chat: up.URL + "/v1", Responses: up.URL + "/v1", Key: "k", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"fake/m1","stream":true,"max_tokens":300,"messages":[{"role":"user","content":"hi"}]}`)))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "unsupported_api_for_model") || chats.Load() != 1 || responses.Load() != 0 {
		t.Fatalf("chat=%d responses=%d: %d %s", chats.Load(), responses.Load(), rec.Code, rec.Body)
	}
	if err := providertest.SetModelAPI("fake/m1", "responses"); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"fake/m1","stream":true,"max_tokens":300,"messages":[{"role":"user","content":"hi"}]}`)))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "check") || chats.Load() != 1 || responses.Load() != 1 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	u := lastUsage(t)
	if u.TTFT <= 0 || u.Output != 1500 {
		t.Fatalf("the reply wasn't timed as a stream: %+v", u)
	}
	if !u.ReasoningHidden || u.FirstReasoning <= 0 || u.FirstReasoning > u.TTFT/2 {
		t.Fatalf("a Responses summary was timed from %d ms, its first content at %d: %+v", u.FirstReasoning, u.TTFT, u)
	}
	if n, w := u.Decode(); n != 1500 || w != u.Millis-u.FirstReasoning {
		t.Fatalf("speed %d tokens in %d ms; want all 1500 over the %d from the request: %+v", n, w, u.Millis-u.FirstReasoning, u)
	}
}
