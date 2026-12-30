package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// ruleUp is a Chat vendor that answers as its key, streaming when asked,
// and counts the prompt as 3000 tokens, 2500 of them read from its cache.
type ruleUp struct {
	mu    sync.Mutex
	key   string
	fail  int
	calls []string // "stream" or "json"
	seen  int      // requests that carried an image
	last  string   // the last request's body
}

func (u *ruleUp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	stream := strings.Contains(string(b), `"stream":true`)
	u.mu.Lock()
	u.calls = append(u.calls, map[bool]string{true: "stream", false: "json"}[stream])
	u.last = string(b)
	if strings.Contains(string(b), "image_url") {
		u.seen++
	}
	fail := u.fail
	u.mu.Unlock()
	if fail != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(fail)
		io.WriteString(w, `{"error":{"message":"down"}}`)
		return
	}
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"id":"x","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"from `+u.key+`"}}]}`,
			`data: {"id":"x","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`data: {"id":"x","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":3000,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":2500}}}`,
			`data: [DONE]`,
		))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"from `+u.key+`"},"finish_reason":"stop"}],`+
		`"usage":{"prompt_tokens":3000,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":2500}}}`)
}

func (u *ruleUp) n() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.calls)
}

// ruled sets up a group of a small model (a/small, 64k, text only) and a
// big one (b/big, 1M, images), a/small first.
func ruled(t *testing.T) (*Server, *ruleUp, *ruleUp) {
	t.Helper()
	fresh(t)
	a, b := &ruleUp{key: "ka"}, &ruleUp{key: "kb"}
	no, yes := false, true
	for _, x := range []struct {
		id, model string
		up        *ruleUp
		m         catalog.Model
	}{
		{"a", "small", a, catalog.Model{ID: "small", Context: 64000, ImageInput: &no}},
		{"b", "big", b, catalog.Model{ID: "big", Context: 1000000, Images: true, ImageInput: &yes}},
	} {
		srv := httptest.NewServer(x.up)
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{ID: x.id, Name: strings.ToUpper(x.id), Key: "k" + x.id, Models: []string{x.model}, Chat: srv.URL + "/v1"}); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive(x.id, srv.URL+"/v1", []catalog.Model{x.m}); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.SaveGroup(provider.Group{Name: "R", Members: []string{"a/small", "b/big"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	return New(), a, b
}

// chat builds a Chat conversation: the user's words, each after the first
// answered by a tool call and its result when tools is set.
func chat(first string, turns []string, toolsAfter int, extra string) string {
	var ms []string
	for i, w := range append([]string{first}, turns...) {
		if i > 0 {
			ms = append(ms, `{"role":"assistant","content":"done"}`)
		}
		ms = append(ms, `{"role":"user","content":`+quote(w)+`}`)
	}
	for i := range toolsAfter {
		id := fmt.Sprintf("c%d", i)
		ms = append(ms, `{"role":"assistant","content":null,"tool_calls":[{"id":"`+id+`","type":"function","function":{"name":"ls","arguments":"{}"}}]}`,
			`{"role":"tool","tool_call_id":"`+id+`","content":"file.txt"}`)
	}
	return `{"model":"group/r"` + extra + `,"messages":[` + strings.Join(ms, ",") + `]}`
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func lastRoute(s *Server) Route {
	s.trace.mu.Lock()
	defer s.trace.mu.Unlock()
	return *s.trace.routes[len(s.trace.routes)-1]
}

func long(tokens int) string { return strings.Repeat("abcd", tokens) }

// magpie's own ask made for a passed-on request (search, vision, the
// router) keeps that request's context, and is taken as magpie's own
// ask, as before #8885, not as the agent it was made for.
func TestOwnAskForPassedOnRequest(t *testing.T) {
	for _, ua := range []string{VisionAgent, RouterAgent} {
		r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		r.Header.Set("User-Agent", ua)
		r = r.WithContext(context.WithValue(r.Context(), callerCtx{}, caller{agent: "claude", via: "laptop"}))
		if got, want := servedAgentOf(r), agentOf(r); got != want {
			t.Errorf("%s: served for %q, want %q", ua, got, want)
		}
	}
}

// Claude Code puts a system message after its tool results: the turn
// still goes on.
func TestTurnInPastTrailingSystem(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		turn       int
		within     bool
	}{
		{"begins", `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"read it"}]},{"role":"system","content":"note"}]}`, 1, false},
		{"tool round", `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"read it"}]},{"role":"system","content":"note"},` +
			`{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Read","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"x"}]},` +
			`{"role":"system","content":[{"type":"text","text":"reminder"}]}]}`, 1, true},
		{"next turn", `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"read it"}]},` +
			`{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Read","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"x"}]},` +
			`{"role":"assistant","content":"done"},{"role":"user","content":"more"},{"role":"system","content":"note"}]}`, 2, false},
	} {
		turn, within := turnOf(provider.Anthropic, []byte(tc.body))
		if turn != tc.turn || within != tc.within {
			t.Errorf("%s: turn %d within %v", tc.name, turn, within)
		}
	}
}

// An unlisted text-only member is passed over for an image as well.
func TestRuleImagesUnlistedMember(t *testing.T) {
	img := `{"model":"group/r","messages":[{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,aGVsbG8="}}]}]}`
	s, a, b := ruled(t)
	p, err := provider.Find("a")
	if err != nil {
		t.Fatal(err)
	}
	p.Unlisted = true
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	if code, out := postAs(t, s, "x", img); code != 200 || a.n() != 0 || b.n() != 1 {
		t.Fatalf("%d %s, a %d b %d", code, out, a.n(), b.n())
	}
}
