package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// beamReasoning400 is Command Code's reflection/beam:free turning a second
// turn away (EDwinpzy on Discord, magpie 0.1.2717): the reporter's words,
// "Missing required parameter: 'messages[N].reasoning_content'", in the
// OpenAI error shape the Provider API answers in.
const beamReasoning400 = `{"error":{"message":"Missing required parameter: 'messages[1].reasoning_content'.","type":"invalid_request_error","param":"messages[1].reasoning_content","code":"missing_required_parameter"}}`

func TestGroupReturnsMissingReasoning(t *testing.T) {
	second := []struct {
		route string
		post  func(*Server) (int, string)
	}{
		{"chat", func(s *Server) (int, string) {
			return postAs(t, s, "", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"Hello! How can I help?"},{"role":"user","content":"what model are you?"}]}`)
		}},
		{"responses", func(s *Server) (int, string) {
			return postResponses(t, s, `{"model":"auto/m","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Hello! How can I help?"}]},{"type":"message","role":"user","content":[{"type":"input_text","text":"what model are you?"}]}]}`)
		}},
	}
	for _, x := range second {
		t.Run(x.route, func(t *testing.T) {
			fresh(t)
			a := &scripted{replies: []reply{{400, "", beamReasoning400}}}
			b := &scripted{replies: []reply{{200, "text/event-stream", chatStreamOK}}}
			scriptedOn(t, "beam", provider.Chat, a)
			scriptedOn(t, "glyph", provider.Chat, b)
			orderedTestGroup(t, "m", "beam/m", "glyph/m")
			s := New()
			code, body := x.post(s)
			if code != 400 || !strings.Contains(body, "messages[1].reasoning_content") || !strings.Contains(body, "missing_required_parameter") || a.n != 1 || b.n != 0 {
				t.Fatalf("%d %s (beam %d, glyph %d)", code, body, a.n, b.n)
			}
			r := s.trace.routes[len(s.trace.routes)-1]
			if len(r.Tries) != 1 || r.Tries[0].Status != 400 || r.Tries[0].Fail != failOther || !strings.Contains(r.Tries[0].Error, "reasoning_content") || lastUsage(t).Status != 400 || r.Tries[0].Rest != nil {
				t.Fatalf("tries %+v", r.Tries)
			}
		})
	}
}

// A request that is itself bad still stops at the first member, and the
// words are read as a demand for reasoning only where they name it.
func TestMissingReasoningIsNotABadRequest(t *testing.T) {
	fresh(t)
	bad := `{"error":{"message":"Missing required parameter: 'messages'.","type":"invalid_request_error","param":"messages","code":"missing_required_parameter"}}`
	a := &scripted{replies: []reply{{400, "", bad}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	scriptedOn(t, "a", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	s := New()
	if code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`); code != 400 || body != bad || a.n != 1 || b.n != 0 {
		t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.n)
	}

	for _, x := range []struct {
		status int
		body   string
	}{
		{400, beamReasoning400},
		{400, `Command Code: Missing required parameter: 'messages[3].reasoning_content'.`},
		// DeepSeek's and Kimi's words for their thinking on a tool turn
		{400, "{\"error\":{\"message\":\"The `reasoning_content` in the thinking mode must be passed back to the API.\",\"type\":\"invalid_request_error\"}}"},
		{400, "{\"error\":{\"message\":\"Missing `reasoning_content` field in the assistant message at message index 1.\",\"type\":\"invalid_request_error\"}}"},
		{400, `{"error":{"message":"thinking is enabled but reasoning_content is missing in assistant tool call message at index 2","type":"invalid_request_error"}}`},
		{422, beamReasoning400},
		{200, beamReasoning400},
		{500, beamReasoning400},
		// the request's own fault
		{400, bad},
		{400, `{"error":{"message":"Missing required parameter: 'model'.","type":"invalid_request_error"}}`},
		{400, `{"error":{"message":"messages[1].content: field required"}}`},
	} {
		// (a bare 'model' was retryable before, read as a model unserved)
		checkErrorOutput(t, x.status, []byte(x.body))
	}
}
