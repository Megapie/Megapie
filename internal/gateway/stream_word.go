package gateway

import (
	"bytes"
	"time"
	"unsafe"

	"github.com/yetone/magpie/internal/provider"
)

// streamWord is a write of a streamed reply that is one whole event with a
// piece of its text and nothing else, shared by the stream readers.
// The zero streamWord is no word.
type streamWord struct {
	b []byte
	// text is the piece as the event writes it, in its quotes; it shares
	// b's bytes
	text []byte
	// proto is whose event it is: Responses or Anthropic
	proto provider.Protocol
}

const (
	streamWordLeast = 64
	streamWordMost  = 4 << 10
)

// wordWriter is a writer that takes a word as it is read.
type wordWriter interface {
	writeWord(w streamWord) (int, error)
}

// streamWordOf reads b as a word, the zero one when it is something else.
func streamWordOf(b []byte) streamWord {
	n := len(b)
	if n < streamWordLeast || n > streamWordMost || b[n-1] != '\n' || b[n-2] != '\n' {
		return streamWord{}
	}
	data := b[:n-2]
	var name []byte
	if v, named := bytes.CutPrefix(data, []byte("event: ")); named {
		name, data, _ = bytes.Cut(v, []byte{'\n'})
	}
	data, ok := bytes.CutPrefix(data, []byte("data: "))
	// several events, or one over several lines, isn't a word
	if !ok || bytes.IndexByte(data, '\n') >= 0 {
		return streamWord{}
	}
	var h eventHead
	if !h.read(data) || h.more || h.deep || name != nil && !h.is(bytesStr(name)) {
		return streamWord{}
	}
	w := streamWord{b: b}
	switch {
	case h.is("response.output_text.delta"):
		w.proto, w.text = provider.Responses, h.raw(h.delta)
	case h.is("content_block_delta"):
		typ, said, whole := h.piece()
		if !whole || typ != "text_delta" {
			return streamWord{}
		}
		w.proto, w.text = provider.Anthropic, unsafe.Slice(unsafe.StringData(said.Raw), len(said.Raw))
	}
	if len(w.text) <= 2 || w.text[0] != '"' {
		return streamWord{}
	}
	if bodyHas(w.text, "[DONE]") || bodyHas(w.text, "message_stop") {
		return streamWord{}
	}
	return w
}

// seeWord is see for a word: it ends nothing.
func (h *holdWriter) seeWord(w streamWord) {
	if !h.ended {
		h.tailN = copy(h.tail[:], w.b[len(w.b)-holdTail:])
	}
}

// refusalAfterWord is refusalAfter for a word: it refuses and calls nothing.
func (h *holdWriter) refusalAfterWord(w streamWord) {
	if len(h.after) > 0 {
		h.refusalAfter(w.b)
	}
}

// seeWord is see for a word once the first text is known.
func (f *firstToken) seeWord(w streamWord) {
	if f.off || f.text == 0 || len(f.pend) > 0 {
		f.see(w.b)
		return
	}
	if f.read += len(w.b); f.read > firstMost {
		f.off = true
		return
	}
	d := max(time.Since(f.start), time.Millisecond)
	f.mark(d, len(w.b))
	if f.again {
		f.text, f.again = d, false
	}
}

// addWord is add for a word.
func (c *liveContentCounter) addWord(w streamWord) {
	if !c.sse || c.skip || len(c.part) > 0 || len(c.data) > 0 || c.proto != w.proto {
		c.add(w.b)
		return
	}
	n := 0
	if jsonStringLen(w.text, &n) {
		c.total += int64(n)
	}
}

// writeWord is Write for a word.
func (w *captureResponseWriter) writeWord(word streamWord) (int, error) {
	w.live.observeWord(word.b, word)
	return w.pass(word.b)
}
