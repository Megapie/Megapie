package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCodexBackgroundRequestsFollowTheirModel(t *testing.T) {
	f := &fake{t: t}
	setup(t, provider.Chat, f)
	s := New()
	reply := sse(
		`data: {"id":"c1","choices":[{"index":0,"delta":{"content":"as sent"}}]}`,
		`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`)
	f.reply = reply
	if r := codexCall(t, s, "fake/m1", ""); r.Code != 200 {
		t.Fatalf("%d: %s", r.Code, r.Body.String())
	}
	for _, kind := range []string{"memory_consolidation", "memgen", "guardian", "ambient_suggestions", "thread_title", "thread_description", "thread_summary", "composer_prediction"} {
		before := f.calls
		f.reply = reply
		rec := codexCall(t, s, "unlisted-model", kind)
		if rec.Code != 404 || f.calls != before {
			t.Errorf("%s: status %d, sent %d times to previous model", kind, rec.Code, f.calls-before)
		}
	}
}

func TestCodexNativeBackgroundReplyIsNotRewritten(t *testing.T) {
	f := &fake{t: t}
	setup(t, provider.Chat, f)
	chatgpt(t, func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil || modelOf(b) != "gpt-6-luna" {
			t.Errorf("model: %s, err %v", modelOf(b), err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"type":"response.completed","response":{"id":"r1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"unchanged"}]}],"usage":{"input_tokens":9,"output_tokens":2}}}`))
	})
	s := New()
	for _, src := range []string{"thread_title", "thread_description", "thread_summary", "composer_prediction", "ambient_suggestions"} {
		rec := codexSideRequest(t, s, src, sideSummarySchema)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "unchanged") || f.calls != 0 {
			t.Errorf("%s: status %d, alternate provider calls %d, body %s", src, rec.Code, f.calls, rec.Body.String())
		}
	}
}

// codexSideRequest is one of the Codex app's hidden side turns as it sends
// one beside its ChatGPT sign-in: on gpt-6-luna, its own model, whatever
// the conversation is on, with the thread's source in its turn metadata
// and the schema its answer must fill in text.format.
func codexSideRequest(t *testing.T, s *Server, source, schema string) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"model":"gpt-6-luna","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Latest message: fixed the login bug"}]}],` +
		`"text":{"format":{"type":"json_schema","name":"codex_output_schema","strict":true,"schema":` + schema + `}}}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	req.Header.Set("session_id", "side-thread")
	req.Header.Set("x-codex-turn-metadata", `{"thread_source":"`+source+`"}`)
	s.Handler().ServeHTTP(rec, req)
	return rec
}

const sideSummarySchema = `{"type":"object","properties":{"summary":{"type":"string"},"compactSummary":{"type":"string","maxLength":60}},"required":["summary","compactSummary"],"additionalProperties":false}`

// codexCall is a request Codex with magpie as its provider sends to
// /v1/responses: a turn of its own (source "") or a call of a kind of its.
func codexCall(t *testing.T, s *Server, model, source string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"`+model+`","stream":true,"input":"hi"}`))
	req.Header.Set("Authorization", "Bearer "+TokenFor("codex"))
	if source != "" {
		req.Header.Set("x-codex-turn-metadata", `{"thread_source":"`+source+`"}`)
	}
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestCodexMemoryOnAQualifiedModelKeepsIt(t *testing.T) {
	fresh(t)
	session, picked := relayOn(t, "third"), relayOn(t, "fourth")
	s := New()
	if rec := codexCall(t, s, "third/gpt-6-astra", ""); rec.Code != 200 {
		t.Fatalf("the turn: %d %s", rec.Code, rec.Body.String())
	}
	for _, kind := range []string{"memory_consolidation", "memgen"} {
		if rec := codexCall(t, s, "fourth/gpt-6-astra", kind); rec.Code != 200 {
			t.Fatalf("%s: %d %s", kind, rec.Code, rec.Body.String())
		}
		if r := lastRoute(s); r.Moved != nil {
			t.Fatalf("%s moved to %q (%s)", kind, r.Moved.To, r.Moved.Why)
		}
	}
	if reqs := session.requests(); len(reqs) != 1 {
		t.Fatalf("the conversation's provider got %d requests, want the turn alone", len(reqs))
	}
	if reqs := picked.requests(); len(reqs) != 2 {
		t.Fatalf("the provider picked for the memories got %d requests", len(reqs))
	}
}

func TestCodexMemoryOnV1StaysOnTheModelItsProviderServes(t *testing.T) {
	fresh(t)
	conv := &relayOfChatGPT{}
	up := httptest.NewServer(conv)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "fourth", Name: "FOURTH", Key: "sk-fourth", Models: []string{"gpt-6-astra", "gpt-6-luna"}, Responses: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	s := New()
	if rec := codexCall(t, s, "fourth/gpt-6-astra", ""); rec.Code != 200 {
		t.Fatalf("the turn: %d %s", rec.Code, rec.Body.String())
	}
	if rec := codexCall(t, s, "gpt-6-luna", "memory_consolidation"); rec.Code != 200 {
		t.Fatalf("memory: %d %s", rec.Code, rec.Body.String())
	}
	reqs := conv.requests()
	if len(reqs) != 2 || modelOf([]byte(reqs[1])) != "gpt-6-luna" {
		t.Fatalf("the conversation's provider got %d requests, the last on %q", len(reqs), modelOf([]byte(reqs[len(reqs)-1])))
	}
	if r := lastRoute(s); r.Moved != nil || r.Provider != "fourth" {
		t.Fatalf("trace: model %q provider %q moved %+v", r.Model, r.Provider, r.Moved)
	}

	if err := provider.Save(provider.Provider{ID: "fourth", Name: "FOURTH", Key: "sk-fourth", Models: []string{"gpt-6-astra"}, Responses: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	if rec := codexCall(t, s, "gpt-6-luna", "memory_consolidation"); rec.Code != 404 || len(conv.requests()) != 2 {
		t.Fatalf("removed memory model: status %d, requests %d", rec.Code, len(conv.requests()))
	}
}
