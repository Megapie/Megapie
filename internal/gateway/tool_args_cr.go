package gateway

import (
	"encoding/json"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// Some replicas of GLM's flash models stitch the fragments of a streamed
// tool call's arguments with CR: each JSON \r escape in the text is a CR
// they put at a token boundary (yetone/magpie#4256), and the client reads
// one broken line a CR. An argument's text says a line ending as the pair
// \r\n, which stays; a \n or a \t stands for itself; a \\r is a backslash
// and an r, no CR at all. Every other \r escape goes, with the little
// content that carries a lone CR of its own losing it, which is the
// cure's cost. The cure runs only on the routes the defect was seen on:
// another model's reply goes as it came, healthy or not.

// glmFlash is whether id, the model as magpie or its upstream names it,
// is one of those flash models, under whatever vendor prefix a relay or
// router gives it.
func glmFlash(id string) bool {
	if i := strings.LastIndexByte(id, '/'); i >= 0 {
		id = id[i+1:]
	}
	return strings.HasPrefix(strings.ToLower(id), "glm-5.3-flash")
}

// glmServed is whether a request for model on p goes to one of those
// models, by magpie's id for it or the name it is sent upstream under.
func glmServed(modelIDs map[string]string, p provider.Provider, model string) bool {
	return glmFlash(model) || glmFlash(provider.UpstreamNameIn(modelIDs, p.ID, model))
}

// crDropper takes a stream of an argument's text, a piece at a time, and
// gives it back without the \r escapes, keeping them the pair \r\n begins.
// An escape cut between two pieces waits in pend for the next one.
type crDropper struct {
	pend string
}

func (d *crDropper) write(s string) string {
	if d.pend != "" {
		s, d.pend = d.pend+s, ""
	}
	return d.scan(s, false)
}

// flush gives back what is pending at the end of the stream: a trailing
// \r escape is alone (nothing follows to pair with it), and goes; a
// trailing backslash is said as it came.
func (d *crDropper) flush() string {
	s := d.pend
	d.pend = ""
	return d.scan(s, true)
}

func (d *crDropper) scan(s string, final bool) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if c := s[i]; c != '\\' {
			b.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(s) {
			if final {
				b.WriteByte(s[i])
				i++
				continue
			}
			d.pend = strings.Clone(s[i:]) // the next piece says what the escape is
			return b.String()
		}
		if s[i+1] == 'r' {
			if i+4 <= len(s) {
				if s[i+2] == '\\' && s[i+3] == 'n' {
					b.WriteString(s[i : i+4]) // \r\n: a line ending, kept
					i += 4
				} else {
					i += 2 // a CR stitched between fragments goes
				}
				continue
			}
			if final { // nothing after it: alone
				i += 2
				continue
			}
			d.pend = strings.Clone(s[i:]) // whether a \n follows is the next piece's to tell
			return b.String()
		}
		b.WriteByte(s[i])
		b.WriteByte(s[i+1])
		i += 2
	}
	return b.String()
}

// dropCR is a call's whole arguments text with the stitched CR gone, for
// the replies said at once: the text arrives complete, so the dropper's
// whole stream is one piece.
func dropCR(s string) string {
	var d crDropper
	return d.write(s) + d.flush()
}

// crBytes takes a custom tool's raw input text, a piece at a time, and
// gives it back without the lone CR bytes: a CRLF pair is the line ending
// it says, and stays. A patch carries real bytes, not JSON escapes, so
// the same cure reads them as bytes; a backslash and an r are two of the
// text's own characters and stand.
type crBytes struct {
	pend string
}

func (d *crBytes) write(s string) string {
	if d.pend != "" {
		s, d.pend = d.pend+s, ""
	}
	return d.scan(s, false)
}

// flush gives back what is pending at the end of the stream: a trailing
// CR is alone, and goes.
func (d *crBytes) flush() string {
	s := d.pend
	d.pend = ""
	return d.scan(s, true)
}

func (d *crBytes) scan(s string, final bool) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\r' {
			b.WriteByte(s[i])
			continue
		}
		if i+1 < len(s) {
			if s[i+1] == '\n' {
				b.WriteString("\r\n") // a line ending, kept
				i++
			} // else a CR stitched between fragments goes
			continue
		}
		if final { // alone at the end: gone
			continue
		}
		d.pend = strings.Clone(s[i:]) // whether an LF follows is the next piece's to tell
		return b.String()
	}
	return b.String()
}

// dropRawCR is a custom tool's whole input text with the lone CR bytes
// gone.
func dropRawCR(s string) string {
	var d crBytes
	return d.write(s) + d.flush()
}

// crEncoder hands its encoder one of those models' reply with the stitched
// CR of its calls' arguments dropped, streamed in pieces. An escape cut at
// a piece's end waits in the dropper for the next, so the events that end
// a call say what it holds: a \r that turned out alone is already gone,
// and a bare \ is said as it came.
type crEncoder struct {
	streamEncoder
	args crDropper
}

func (e *crEncoder) event(ev Event) {
	switch ev.Kind {
	case KToolArgs:
		if ev.Text = e.args.write(ev.Text); ev.Text == "" {
			return // held: what the next piece may finish
		}
	case KToolStart:
		e.say(e.args.flush()) // the last call's tail, before this one opens
		e.args = crDropper{}
	case KStop:
		e.say(e.args.flush())
	}
	e.streamEncoder.event(ev)
}

// say gives a call's held tail to its encoder: say gets "" for a tail
// that turned out to be a lone \r, and says anything else as it came.
func (e *crEncoder) say(tail string) {
	if tail != "" {
		e.streamEncoder.event(Event{Kind: KToolArgs, Text: tail})
	}
}

// crResult is a whole reply from one of those models with the stitched CR
// of its calls' arguments dropped.
func crResult(res Result) Result {
	var parts []Part
	for i, p := range res.Parts {
		if p.Kind != ToolCall || len(p.Args) == 0 {
			continue
		}
		if a := dropCR(string(p.Args)); a != string(p.Args) {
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
