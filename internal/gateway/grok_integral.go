package gateway

import (
	"encoding/json"
	"strings"
)

// Models write a whole number in a tool call's arguments with a fraction
// of zeros ("yield_time_ms":2500.0, "session_id":17277.0), whoever serves
// them: Grok's do it on every turn (#1431, 11 of 11 turns on grok-4.6 and
// grok-4.7 through a relay), and muse-spark wrote tool_search's limit as
// 8.0 through the gateway (#3152). Codex reads such fields as u64, usize,
// i32 or i64 (exec_command, write_stdin, shell's timeout_ms, sleep,
// tool_search's limit, wait), though their schemas say "number", and serde
// turns the whole call away: "failed to parse function arguments: invalid
// type: floating point `2500.0`, expected u64". Any client that types its
// arguments strictly does the same.
//
// In a reply, a number in a call's arguments written with a fraction of
// zeros and no exponent loses that fraction: 2500.0 is written 2500. JSON
// has one kind of number, so 2500 is the same value to every client, and
// one that took 2500.0 takes 2500; a tool's schema isn't asked, since
// Codex's own say "number" for the integers it reads. Strings, keys, other
// fractions (2.5) and exponents (2.5e3) stay as written.
//
// The rule is applied to the arguments as a stream of text, so it gives
// the same arguments whether they come whole or in deltas cut anywhere:
// what the deltas of a call add up to is what its done events say.

// grokModel is whether id, the model as magpie or its upstream names it, is
// one of Grok's, under whatever vendor prefix a relay or router gives it
// (xai/grok-4.5, x-ai/grok-4). Grok's schema quirks (grok_schema.go) are
// still Grok's alone; whole floats in calls' arguments are every model's.
func grokModel(id string) bool {
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	return strings.HasPrefix(strings.ToLower(id), "grok")
}

// wholeNums drops the zero fraction of each number in a stream of JSON
// text, fed to it a piece at a time. It holds only a fraction of zeros
// (".0", ".00") until it knows whether the number ends there, in which
// case the fraction is dropped, or goes on (2500.05, 2500.0e3), in which
// case it is written as it came; so a piece never waits on the next one
// for anything but such a fraction, and nothing is held at the end.
type wholeNums struct {
	str, esc bool // in a string, after its backslash
	num      bool // in a number
	asIs     bool // the rest of this number goes as written
	zeros    int  // a fraction of zeros held: its dot, then its zeros
}

func (n *wholeNums) feed(s string) string {
	var b strings.Builder
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if n.num {
			switch {
			case n.zeros > 0 && c == '0':
				n.zeros++
				continue
			case n.zeros > 0 && (c >= '1' && c <= '9' || c == 'e' || c == 'E'):
				// Only a fraction split across deltas has bytes outside s.
				if n.zeros > i {
					b.WriteByte('.')
					b.WriteString(strings.Repeat("0", n.zeros-i-1))
				}
				n.zeros, n.asIs = 0, true
				continue
			case n.zeros == 0 && c == '.' && !n.asIs:
				n.zeros = 1
				continue
			case n.zeros == 0 && (c >= '0' && c <= '9' || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-'):
				if c == 'e' || c == 'E' || c == '.' {
					n.asIs = true
				}
				continue
			}
			if n.zeros > 0 {
				if i > n.zeros {
					b.WriteString(s[start : i-n.zeros])
				}
				start = i
			}
			n.num, n.asIs, n.zeros = false, false, 0
		}
		if n.str {
			if n.esc {
				n.esc = false
				continue
			}
			at := strings.IndexAny(s[i:], `"\`)
			if at < 0 {
				break
			}
			i += at
			if s[i] == '"' {
				n.str = false
			} else {
				n.esc = true
			}
			continue
		}
		switch {
		case c == '"':
			n.str = true
		case c == '-' || c >= '0' && c <= '9':
			n.num = true
		}
	}
	tail := s[start:max(start, len(s)-n.zeros)]
	if b.Len() == 0 {
		return tail
	}
	b.WriteString(tail)
	return b.String()
}

// wholeArgs is a call's whole arguments with the zero fraction of each of
// their numbers dropped.
func wholeArgs(s string) string {
	if !strings.Contains(s, ".") {
		return s
	}
	var n wholeNums
	return n.feed(s)
}

// wholeEncoder hands its encoder a reply with the zero fractions dropped
// from its calls' arguments, streamed in pieces. A call to a custom tool
// keeps its arguments as they came (customTool).
type wholeEncoder struct {
	streamEncoder
	args  wholeNums
	named map[string]nsTool // the request's namespaced tools
	asIs  bool              // the open call is to a custom tool
}

func (e *wholeEncoder) event(ev Event) {
	switch ev.Kind {
	case KToolStart:
		e.args, e.asIs = wholeNums{}, customTool(e.named, ev.Name)
	case KToolArgs:
		if e.asIs {
			break
		}
		if ev.Text = e.args.feed(ev.Text); ev.Text == "" {
			return // held: a fraction of zeros the next piece may end
		}
	}
	e.streamEncoder.event(ev)
}

// A custom tool's call is left as it came: its arguments hold the tool's
// free-form input, code or a patch, as one string, not numbers a client
// reads as integers. A model offered the tool as a function writes quotes
// in that string it does not escape, and wholeNums, reading the text
// between two of them as outside a string, dropped the zero fractions
// there: "2.0" in the code reached the tool as "2", "1.0.2" as "1.2".
func customTool(named map[string]nsTool, name string) bool {
	return named[name].Custom
}

// wholeResult is a whole reply with its calls' arguments' zero fractions
// dropped, but for a custom tool's calls.
func wholeResult(res Result, named map[string]nsTool) Result {
	var parts []Part
	for i, p := range res.Parts {
		if p.Kind != ToolCall || len(p.Args) == 0 || customTool(named, p.Name) {
			continue
		}
		if a := wholeArgs(string(p.Args)); a != string(p.Args) {
			if parts == nil {
				parts = append([]Part(nil), res.Parts...)
			}
			parts[i].Args = json.RawMessage(a)
		}
	}
	if parts != nil {
		res.Parts = parts
	}
	return res
}
