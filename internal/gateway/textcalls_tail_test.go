package gateway

import (
	"encoding/json"
	"testing"
)

// A heredoc whose quotes the model left unescaped: the JSON object closed
// early, at a quote inside the command, and the command went to the agent
// cut short (#1945). Such a block is no call: the text goes on as it was,
// for the agent to see and the model to write again.
func TestTextWrittenCallCutEarlyNotCalled(t *testing.T) {
	block := `<tool_call>{"name":"bash","arguments":{"command":"python3 - <<'PY'\nimport json\nprint(json.dumps({\"名\": 'v', \"n\": {\"x\": \"y"}}))\nPY\n | tail -8","timeout":180000}}</tool_call>`
	text, calls, finish, raw := relayedChat(t, `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}],`+textCallTools+`}`,
		chunkOf(block), stopChunk)
	if len(calls) != 0 || finish != "stop" || text != block {
		var a map[string]any
		json.Unmarshal([]byte(calls["bash"]), &a)
		t.Fatalf("text %q calls %v (%v) finish %q\n%s", text, calls, a, finish, raw)
	}
	text, calls, _, _ = relayedChat(t, `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}],`+textCallTools+`}`,
		chunkOf(`<tool_call>{"name":"bash","arguments":{"command":"ls"}}`+"\nDone."), stopChunk)
	if len(calls) != 0 || text != `<tool_call>{"name":"bash","arguments":{"command":"ls"}}`+"\nDone." {
		t.Fatalf("no close: text %q calls %v", text, calls)
	}
}
