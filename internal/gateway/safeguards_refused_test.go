package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestSafeguardsPreservedOnRefusal(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		json.Unmarshal(b, &m)
		mu.Lock()
		bodies = append(bodies, m)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if _, ok := m["safeguards"]; ok {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"safeguards: Extra inputs are not permitted","type":"invalid_request_error"}}`)
			return
		}
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5.5","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "cop", Name: "Cop", Key: "k", Anthropic: srv.URL,
		Models: []string{"claude-opus-5.5"}}); err != nil {
		t.Fatal(err)
	}
	body := `{"model":"cop/claude-opus-5.5","max_tokens":64,"safeguards":{"dangerous_tool_use":{"enabled":true}},` +
		`"messages":[{"role":"user","content":[{"type":"text","text":"say pong"}]}]}`
	h := New().Handler()
	post := func() {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "safeguards: Extra inputs are not permitted") {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
	}
	all := func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), bodies...)
	}
	for i := range 2 {
		post()
		sent := all()
		if len(sent) != i+1 {
			t.Fatalf("turn %d got %d calls", i, len(sent))
		}
		if !sameFormat(t, jsonOf(sent[i]["safeguards"]), `{"dangerous_tool_use":{"enabled":true}}`) {
			t.Fatalf("safeguards changed: %v", sent[i])
		}
		if msgs, _ := sent[i]["messages"].([]any); len(msgs) != 1 || !strings.Contains(jsonOf(msgs), "say pong") {
			t.Fatalf("messages = %v", msgs)
		}
	}
}

// A provider that takes the safeguards (Anthropic's own API) keeps getting
// them: only a refusal naming them leaves them out.
func TestSafeguardsKeptWhereTaken(t *testing.T) {
	fresh(t)
	var got []map[string]any
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		json.Unmarshal(b, &m)
		mu.Lock()
		got = append(got, m)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Anthropic: srv.URL,
		Models: []string{"claude-opus-5-5"}}); err != nil {
		t.Fatal(err)
	}
	body := `{"model":"relay/claude-opus-5-5","max_tokens":64,"safeguards":{"dangerous_tool_use":{"enabled":true}},` +
		`"messages":[{"role":"user","content":"hi"}]}`
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("asked %d times", len(got))
	}
	if _, ok := got[0]["safeguards"]; !ok {
		t.Fatalf("safeguards left out where taken: %v", got[0])
	}
}
