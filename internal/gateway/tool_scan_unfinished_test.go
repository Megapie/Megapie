package gateway

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"
)

// emo172 (#4866): a reply that ended unfinished under a 200 is no task
// done. Its error event, a Responses reply failed or incomplete, one cut
// at its length are seen in every wire format, split anywhere; a success
// that only names an error ("error":null, a mention in text) is not. A
// tool search Codex runs itself is a tool call.
func TestReplyScanUnfinished(t *testing.T) {
	for _, c := range []struct {
		name, body  string
		cut, called bool
	}{
		// the ChatGPT backend's, as Codex got them (a tool's item is no
		// reply's end, every other line is)
		{"responses failed", `data: {"type":"response.failed","sequence_number":1,"response":{"id":"r0","status":"failed","error":{"code":"usage_limit_reached","message":"You've hit your usage limit. Upgrade to Pro, or try again in 2 hours."}}}`, true, false},
		{"responses incomplete", `data: {"type":"response.incomplete","response":{"id":"resp_cut","object":"response","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"reasoning","id":"rs_1","summary":[]}]}}`, true, false},
		{"responses error event", `data: {"type": "error","code":"server_error","message":"An error occurred while processing your request."}`, true, false},
		{"responses completed", `data: {"type":"response.completed","response":{"id":"r1","status":"completed","error":null,"incomplete_details":null,"output":[{"type":"message","content":[{"type":"output_text","text":"the \"type\":\"error\" case is fixed"}]}]}}`, false, false},
		{"responses tool search", `data: {"type":"response.output_item.done","item":{"type":"tool_search_call","execution":"client","call_id":"ts_1","status":"completed","arguments":{"query":"calendar"}}}`, false, true},
		// Anthropic's
		{"anthropic error", "event: error\n" + `data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, true, false},
		{"anthropic max_tokens", `data: {"type":"message_delta","delta":{"stop_reason":"max_tokens","stop_sequence":null},"usage":{"output_tokens":32000}}`, true, false},
		{"anthropic end_turn", `data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":12}}`, false, false},
		// Chat's
		{"chat error", `data: {"error":{"message":"upstream overloaded","type":"api_error"}}`, true, false},
		{"chat length", `data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`, true, false},
		{"chat stop", `data: {"id":"c1","choices":[{"index":0,"delta":{"content":"set \"error\":{} and \"finish_reason\":\"length\""},"finish_reason":"stop"}]}`, false, false},
		// Gemini's
		{"gemini max tokens", `data: {"candidates":[{"content":{"parts":[{"text":"so"}],"role":"model"},"finishReason": "MAX_TOKENS"}]}`, true, false},
		{"gemini error", `data: {"error":{"code":502,"message":"no reply","status":"UNAVAILABLE"}}`, true, false},
		{"gemini stop", `data: {"candidates":[{"content":{"parts":[{"text":"so"}],"role":"model"},"finishReason":"STOP"}]}`, false, false},
	} {
		for _, at := range []int{0, 1, 9, 17, len(c.body) / 2, len(c.body) - 3} {
			var s toolScan
			at = min(max(at, 0), len(c.body))
			s.add([]byte(c.body[:at]))
			s.add([]byte(c.body[at:]))
			if s.cut != c.cut || s.called() != c.called || s.ended == c.called {
				t.Errorf("%s split at %d: cut %v called %v ended %v", c.name, at, s.cut, s.called(), s.ended)
			}
		}
	}
	// the agent gone before the reply's end is unfinished; gone after it,
	// as Codex hangs up once it has response.completed, is not
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	mid := &toolScan{ctx: ctx}
	mid.add([]byte(`data: {"type":"response.output_text.delta","delta":"wor"}`))
	if !mid.unfinished() {
		t.Error("gone mid-reply: finished")
	}
	whole := &toolScan{ctx: ctx}
	whole.add([]byte(`data: {"type":"response.completed","response":{"id":"r1","status":"completed"}}`))
	if whole.unfinished() {
		t.Error("gone after the reply's end: unfinished")
	}
	var none *toolScan
	none.add([]byte(`"type":"error"`))
	if none.unfinished() {
		t.Fatal("a nil scan unfinished")
	}
}

// cancelOnWrite is an agent that goes away (Esc, a closed window) once the
// reply has begun reaching it.
type cancelOnWrite struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
	once   sync.Once
}

func (c *cancelOnWrite) Write(p []byte) (int, error) {
	n, err := c.ResponseRecorder.Write(p)
	c.once.Do(c.cancel)
	return n, err
}
