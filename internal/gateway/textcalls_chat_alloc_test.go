package gateway

import (
	"bytes"
	"strings"
	"testing"
)

func relayChatText(stream []byte, chunk int) []byte {
	calls := &textCallTidy{names: map[string]bool{"Read": true}}
	defer calls.buf.free()
	var out []byte
	for at := 0; at < len(stream); at += chunk {
		out = append(out, calls.write(stream[at:min(at+chunk, len(stream))])...)
	}
	return append(out, calls.flush()...)
}

func TestChatTextDeltaGoesAsItCame(t *testing.T) {
	const delta = `data: { "id":"chat-1", "choices":[{"index":0,"delta":{"content":"你好\nworld!"},"finish_reason":null}]}` + "\r\n\r\n"
	stream := []byte(": ready\n\n" + strings.Repeat(delta, 100) +
		`data: { "choices":[{"delta":{"content":"a \u003c 2","tool_calls":null}}], "created":9007199254740993}` + "\n\n" +
		`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]")
	for _, size := range []int{1, 7, 512, len(stream)} {
		if got := relayChatText(stream, size); !bytes.Equal(got, stream) {
			t.Errorf("read size %d changed %d bytes to %d, first line %q", size, len(stream), len(got), nextLine(bytes.TrimPrefix(got, []byte(": ready\n\n"))))
		}
	}
	allocs := testing.AllocsPerRun(20, func() { relayChatText(stream, 512) })
	t.Logf("100 text deltas: %.0f allocations", allocs)
	if allocs > 250 {
		t.Errorf("100 text deltas made %.0f allocations, want at most 250", allocs)
	}
}

func TestChatToolMarkAcrossEscapedDeltas(t *testing.T) {
	stream := []byte(`data: {"choices":[{"delta":{"content":"hello \u003C"}}]}` + "\n\n" +
		`data: {"choices":[{"delta":{"content":"tool_call>{\"name\":\"Read\",\"arguments\":{}}</tool_call>"}}]}` + "\n\n" +
		`data: {"id":"r","created":9007199254740993,"choices":[{"delta":{},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n")
	for _, size := range []int{1, 7, len(stream)} {
		got := string(relayChatText(stream, size))
		if !strings.Contains(got, `"content":"hello "`) || !strings.Contains(got, `"name":"Read"`) || !strings.Contains(got, `"finish_reason":"tool_calls"`) || strings.Count(got, `"created":9007199254740993`) != 2 || strings.Contains(got, "</tool_call>") || !strings.HasSuffix(got, "data: [DONE]\n\n") {
			t.Errorf("read size %d lost the call or its metadata:\n%s", size, got)
		}
	}
}
