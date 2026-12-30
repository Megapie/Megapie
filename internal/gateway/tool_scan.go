package gateway

import (
	"bytes"
	"context"
	"github.com/yetone/magpie/internal/provider"
	"net/http"
)

func sessionTurnKey(r *Route) string {
	session := r.Session
	if session == "" {
		session = r.Conv
	}
	return r.Agent + "\x00" + session
}

// toolScan sees whether a reply going to the agent asks it to run a tool,
// in any of the wire formats: an Anthropic tool_use block or stop_reason,
// a Chat finish_reason of tool_calls (function_call before it), a
// Responses output item a client runs, a Gemini functionCall part. Only a
// JSON value is looked at ("type":"tool_use"), never a key, as a Chat
// delta may hold "tool_calls":[] with none; a string's escaped quotes
// (\"tool_use\") never match.
//
// It sees too whether the reply ended unfinished (#4866, emo172): an error
// event under a 200 (Anthropic's and Responses' "type":"error", Chat's and
// Gemini's "error":{…}), a Responses reply failed or incomplete, a reply
// cut at its length (max_tokens, length, MAX_TOKENS); and whether the
// agent went away before the reply's last event, Esc or a closed window.
// None of these is the task done, whatever status the request ends with.
type toolScan struct {
	tail  [toolScanTail]byte // the last bytes seen, tail[:tailN]
	tailN int
	saw   bool
	cut   bool            // the reply said it ended unfinished
	ended bool            // the reply's last event, or a stop reason, went by
	ctx   context.Context // the agent's request: done when it went away
}

var toolValues = [][]byte{
	[]byte(`"tool_use"`), []byte(`"tool_calls"`), []byte(`"function_call"`),
	[]byte(`"custom_tool_call"`), []byte(`"local_shell_call"`), []byte(`"shell_call"`),
	[]byte(`"apply_patch_call"`), []byte(`"computer_call"`), []byte(`"mcp_approval_request"`),
}

var geminiCall = []byte(`"functionCall"`)

// replyMark is a member of a reply's JSON: a key and how its value starts.
// The key is matched with its quotes, so a key a string holds, escaped
// (\"type\"), never matches.
type replyMark struct{ key, value []byte }

func mark(key, value string) replyMark { return replyMark{[]byte(key), []byte(value)} }

// cutMarks say a reply ended unfinished, in each wire format.
var cutMarks = []replyMark{
	mark(`"type"`, `"error"`), // Anthropic's and Responses' error event
	mark(`"type"`, `"response.failed"`), mark(`"type"`, `"response.incomplete"`), mark(`"type"`, `"response.cancelled"`),
	mark(`"error"`, `{`), // Chat's and Gemini's error, a failed response's; a success has "error":null
	mark(`"stop_reason"`, `"max_tokens"`), mark(`"stop_reason"`, `"model_context_window_exceeded"`),
	mark(`"finish_reason"`, `"length"`), mark(`"finishReason"`, `"MAX_TOKENS"`),
}

// endMarks say a reply got to its end; a cut one ends it too.
var endMarks = []replyMark{
	mark(`"type"`, `"response.completed"`), mark(`"type"`, `"message_stop"`),
	mark(`"stop_reason"`, `"`), mark(`"finish_reason"`, `"`), mark(`"finishReason"`, `"`),
}

// clientTool is a Responses item Codex runs itself that isn't one of
// toolValues: a tool_search_call it runs ("execution":"client"), which a
// search the backend ran itself doesn't say.
var clientTool = mark(`"execution"`, `"client"`)

// toolScanTail is how much of a reply a piece is read after: longer than
// any value with its colon and spaces.
const toolScanTail = 64

func (s *toolScan) add(p []byte) {
	if s == nil || len(p) == 0 || s.saw && s.cut {
		return
	}
	// tail and piece are read joined; an event's piece fits on the stack.
	// Both were copied to the heap on every write, ~2 allocations an event.
	var buf [1024]byte
	if s.tailN+len(p) <= len(buf) {
		b := append(append(buf[:0], s.tail[:s.tailN]...), p...)
		s.see(scanReply(b), b)
		s.tailN = copy(s.tail[:], b[len(b)-min(len(b), toolScanTail):])
		return
	}
	// a longer piece is read where it is, and joined to the tail only as
	// far as a mark begun in the tail reaches: it was copied whole with
	// the tail into a buffer of its size (~90 KB of a long reply's, and
	// two copies of each read). Each mark is read in one or the other
	// with what it is read with joined, its spaces aside.
	w := append(append(buf[:0], s.tail[:s.tailN]...), p[:2*toolScanTail]...)
	s.see(scanReply(w), w)
	s.see(scanReply(p), p)
	s.tailN = copy(s.tail[:], p[len(p)-toolScanTail:])
}

// see notes what scanReply found in b, and b's end of the reply.
func (s *toolScan) see(says replySays, b []byte) {
	s.saw = s.saw || says&saysTool != 0
	if !s.cut && says&saysCut != 0 {
		s.cut, s.ended = true, true
	}
	if !s.ended {
		s.ended = says&saysEnd != 0 || bodyHas(b, "data: [DONE]") || bodyHas(b, "data:[DONE]") ||
			bodyHas(b, "event: message_stop") || bodyHas(b, "event:message_stop")
	}
}

// replySays is what scanReply found in a piece of a reply.
type replySays uint8

const (
	saysTool replySays = 1 << iota // a tool call (toolValues, geminiCall, clientTool)
	saysCut                        // one of cutMarks
	saysEnd                        // one of endMarks
)

// replyNeedle is one of toolScan's needles, every one a quoted word: a
// value of toolValues, a call when a colon is before it; Gemini's call
// key, one when a colon is after it; a mark's key, with what each value
// after it says.
type replyNeedle struct {
	text   []byte
	id     int
	value  bool
	gemini bool
	marks  []markSays
}

type markSays struct {
	value []byte
	says  replySays
}

// replyNeedles are the needles by the byte after their quote. A piece was
// searched for each needle and each mark apart, ~28 times, and "type",
// in every event, was stopped at by six of them; scanReply looks once at
// each quote (~13% of a native stream's CPU, BenchmarkScratchLongStream).
var replyNeedles, replyNeedleCount = func() (t [256][]replyNeedle, n int) {
	at := func(text []byte) *replyNeedle {
		for i := range t[text[1]] {
			if string(t[text[1]][i].text) == string(text) {
				return &t[text[1]][i]
			}
		}
		t[text[1]] = append(t[text[1]], replyNeedle{text: text, id: n})
		n++
		return &t[text[1]][len(t[text[1]])-1]
	}
	for _, v := range toolValues {
		at(v).value = true
	}
	at(geminiCall).gemini = true
	for _, set := range []struct {
		marks []replyMark
		says  replySays
	}{{cutMarks, saysCut}, {endMarks, saysEnd}, {[]replyMark{clientTool}, saysTool}} {
		for _, m := range set.marks {
			k := at(m.key)
			k.marks = append(k.marks, markSays{m.value, set.says})
		}
	}
	return t, n
}()

// scanReply is what the needles find in b, as searching b for each did:
// a value is taken wherever it is, and a key (a mark's, Gemini's call)
// at each place found after the end of the one before.
func scanReply(b []byte) (says replySays) {
	var next [32]int // where each key is looked for from
	for i := 0; i+1 < len(b); {
		j := bytes.IndexByte(b[i:], '"')
		if j < 0 || i+j+1 >= len(b) {
			break
		}
		at := i + j
		i = at + 1
		for k := range replyNeedles[b[at+1]] {
			n := &replyNeedles[b[at+1]][k]
			if len(b)-at < len(n.text) || string(b[at:at+len(n.text)]) != string(n.text) {
				continue
			}
			if n.value {
				if k := bytes.TrimRight(b[:at], " \t\r\n"); len(k) > 0 && k[len(k)-1] == ':' {
					says |= saysTool
				}
			}
			if (n.gemini || len(n.marks) > 0) && at >= next[n.id] {
				end := at + len(n.text)
				next[n.id] = end
				rest := bytes.TrimLeft(b[end:], " \t\r\n")
				if len(rest) == 0 || rest[0] != ':' {
					continue
				}
				if n.gemini {
					says |= saysTool
				}
				v := bytes.TrimLeft(rest[1:], " \t\r\n")
				for _, m := range n.marks {
					if bytes.HasPrefix(v, m.value) {
						says |= m.says
					}
				}
			}
		}
	}
	return says
}

// called reports whether the reply called a tool; false for a nil scan.
func (s *toolScan) called() bool { return s != nil && s.saw }

// unfinished reports whether the reply ended without the task done: it said
// it failed or was cut, or the agent went away before its end; false for a
// nil scan.
func (s *toolScan) unfinished() bool {
	return s != nil && (s.cut || s.ctx != nil && s.ctx.Err() != nil && !s.ended)
}

// agentTurnOf says whether a request is of its agent's turn, with the scan its
// reply goes through when it is: not one the agent makes on the side
// (kind) or a Claude Code subagent's.
func agentTurnOf(r *http.Request, kind string) (bool, *toolScan) {
	if sub, _ := subagentOf(r.Header); kind != "" || sub != "" {
		return false, nil
	}
	return true, &toolScan{ctx: r.Context()}
}

// dirOf reads the folder body says its agent works in, when asked.
func dirOf(proto provider.Protocol, body []byte) func() string {
	return func() string {
		return factsOf(proto, body).dir
	}
}
