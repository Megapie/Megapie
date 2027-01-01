package gateway

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

// The report's lines (Zhenzhen on Discord, Claude Desktop 3.1623.0 on
// "Fable 5.1 High", magpie 0.1.1327): the model wrote its calls in the
// form a conversation told as text gives past calls, ids made up.
const (
	reportedPlanCall = `[tool call mcp__magpie__mcp__ccd_turn__update_plan id=toolu_0Validate args={"advance":true}]`
	reportedBashCall = `[tool call mcp__magpie__Bash id=toolu_0Validate bash args={"command":"cd /Users/... && git diff --check ..."}]`
)

// textCallTurn is a streamed reply whose words are chunks, ended as Claude
// Code ends a turn: end_turn and its result.
func textCallTurn(id string, chunks ...string) []string {
	lines := []string{
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"` + id + `","model":"claude-fable-5-1","usage":{"input_tokens":3,"output_tokens":1}}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}`,
	}
	for _, c := range chunks {
		b, _ := json.Marshal(c)
		lines = append(lines, `{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":`+string(b)+`}}}`)
	}
	return append(lines,
		`{"type":"stream_event","event":{"type":"content_block_stop","index":0}}`,
		`{"type":"stream_event","event":{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":40}}}`,
		`{"type":"stream_event","event":{"type":"message_stop"}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"done"}`,
	)
}

// stdinOf gives run an input that records each line it is told.
func stdinOf(t *testing.T, run *subscriptionRun) func() []string {
	t.Helper()
	w := &linesTold{}
	run.stdin = w
	return w.lines
}

// linesTold keeps what a run is told as each write is made, so a test reads
// it the moment the reply is in. A pipe's write returned before its reader
// had kept the line, and the check could come first (CI, 843417957).
type linesTold struct {
	mu   sync.Mutex
	part string
	told []string
}

func (w *linesTold) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.part += string(b)
	for {
		i := strings.IndexByte(w.part, '\n')
		if i < 0 {
			return len(b), nil
		}
		w.told = append(w.told, w.part[:i])
		w.part = w.part[i+1:]
	}
}

func (w *linesTold) Close() error { return nil }

func (w *linesTold) lines() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.told...)
}

// A run with no input to tell (one that ends by itself) gives the client the
// words as written, as before.
func TestClaudeTextToolCallsWithoutInput(t *testing.T) {
	text, stop, _, _, raw, _, _ := claudeReply(t, &subscriptionRun{}, textCallTurn("msg_text", "a\n"+reportedPlanCall), true)
	if text != "a\n"+reportedPlanCall || stop != "end_turn" {
		t.Fatalf("reply %q stop %q:\n%s", text, stop, raw)
	}
}

// A conversation told as text says its "[tool call …]" lines are a
// record, and that writing one calls nothing: for a run started anew and
// for a turn told with the client's own calls. One with no calls is told
// as before.
func TestClaudePromptSaysPastCallsAreARecord(t *testing.T) {
	msgs := []Message{
		{Role: "user", Parts: []Part{{Kind: Text, Text: "check the diff"}}},
		{Role: "assistant", Parts: []Part{{Kind: ToolCall, ID: "toolu_01", Name: "Bash", Args: json.RawMessage(`{"command":"git diff --check"}`)}}},
		{Role: "user", Parts: []Part{{Kind: ToolResult, CallID: "toolu_01", Text: "clean"}}},
		{Role: "assistant", Parts: []Part{{Kind: Text, Text: "clean"}}},
		{Role: "user", Parts: []Part{{Kind: Text, Text: "go on"}}},
	}
	tools := []Tool{{Name: "Bash"}}
	all := func(blocks []map[string]any) string {
		var s strings.Builder
		for _, b := range blocks {
			t, _ := b["text"].(string)
			s.WriteString(t)
		}
		return s.String()
	}
	blocks, err := renderClaudePrompt(&Request{Messages: msgs, Tools: tools})
	if err != nil {
		t.Fatal(err)
	}
	if got := all(blocks); !strings.HasSuffix(got, pastCallsNote+"\n\n</current_turn>") || !strings.Contains(got, "[tool call mcp__tools__Bash id=toolu_01") {
		t.Fatalf("started anew:\n%s", got)
	}
	if got := all(renderClaudeTurn(msgs[1:3], tools)); !strings.HasSuffix(got, "\n\n"+pastCallsNote) {
		t.Fatalf("the turn since:\n%s", got)
	}
	for _, m := range [][]Message{{msgs[0]}, {msgs[0], msgs[3], msgs[4]}} {
		blocks, _ := renderClaudePrompt(&Request{Messages: m, Tools: tools})
		if got := all(blocks) + all(renderClaudeTurn(m, tools)); strings.Contains(got, pastCallsNote) {
			t.Fatalf("no calls, yet told:\n%s", got)
		}
	}
}

// The same told in whole messages, as Claude Code tells an answer it asked
// for again without a stream.
func TestClaudeTextToolCallsUnstreamed(t *testing.T) {
	run := &subscriptionRun{}
	told := stdinOf(t, run)
	words, _ := json.Marshal("Validating.\n" + reportedBashCall)
	lines := []string{
		`{"type":"assistant","message":{"id":"msg_whole","model":"claude-fable-5-1","role":"assistant","content":[{"type":"text","text":` + string(words) + `}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":40}}}`,
		`{"type":"result","subtype":"success","result":"done"}`,
	}
	text, stop, _, _, raw, ended, ok := claudeReply(t, run, lines, false)
	if text != "Validating.\n"+reportedBashCall || stop != "end_turn" || ended != "stop" || !ok || len(told()) != 0 {
		t.Fatalf("reply %q stop %q, run ended %q %v, told %q:\n%s", text, stop, ended, ok, told(), raw)
	}
}

func TestClaudeTextDoesNotPromptAgain(t *testing.T) {
	run := &subscriptionRun{}
	told := stdinOf(t, run)
	text, stop, _, _, raw, ended, ok := claudeReply(t, run, textCallTurn("msg_text", reportedPlanCall[:3], reportedPlanCall[3:]), false)
	if text != reportedPlanCall || stop != "end_turn" || ended != "stop" || !ok || len(told()) != 0 {
		t.Fatalf("text %q, stop %s, end %s %v, follow-ups %v, reply %s", text, stop, ended, ok, told(), raw)
	}
}
