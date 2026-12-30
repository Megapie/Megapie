package gateway

import "testing"

func TestToolScan(t *testing.T) {
	for _, c := range []struct {
		name, body string
		want       bool
	}{
		{"anthropic block", `event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"Bash","input":{}}}`, true},
		{"anthropic stop", `{"type":"message_delta","delta":{"stop_reason": "tool_use"}}`, true},
		{"anthropic end_turn", `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`, false},
		{"anthropic server tool", `{"type":"content_block_start","content_block":{"type":"server_tool_use","name":"web_search"}}`, false},
		{"chat", `{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`, true},
		{"chat legacy", `{"choices":[{"finish_reason":"function_call"}]}`, true},
		{"chat empty calls", `{"choices":[{"delta":{"content":"hi","tool_calls":[]},"finish_reason":"stop"}]}`, false},
		{"responses", `{"type":"response.output_item.added","item":{"type":"function_call","name":"shell"}}`, true},
		{"responses custom", `{"type":"response.output_item.done","item":{"type":"custom_tool_call","name":"apply_patch"}}`, true},
		{"responses shell", `{"type":"response.output_item.added","item":{"type":"local_shell_call"}}`, true},
		{"responses search", `{"type":"response.output_item.added","item":{"type":"web_search_call"}}`, false},
		{"responses text", `{"type":"response.completed","response":{"status":"completed","output":[{"type":"message"}],"tools":[{"type":"function","name":"shell"}]}}`, false},
		{"gemini", `{"candidates":[{"content":{"parts":[{"functionCall" : {"name":"ls","args":{}}}]}}]}`, true},
		{"escaped mention", `{"delta":{"text":"set \"type\":\"tool_use\" and \"functionCall\": here"}}`, false},
	} {
		for _, at := range []int{0, 1, 17, len(c.body) / 2, len(c.body) - 3} {
			var s toolScan
			at = min(max(at, 0), len(c.body))
			s.add([]byte(c.body[:at]))
			s.add([]byte(c.body[at:]))
			if s.called() != c.want {
				t.Errorf("%s split at %d: called %v", c.name, at, s.called())
			}
		}
	}
	var none *toolScan
	none.add([]byte(`"type":"tool_use"`))
	if none.called() {
		t.Fatal("a nil scan saw a call")
	}
}
