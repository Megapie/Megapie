package gateway

import "math/bits"

type relayStage interface {
	write([]byte) []byte
	flush() []byte
}

type relayStages []relayStage

func (s relayStages) write(b []byte) []byte {
	for _, stage := range s {
		if len(b) == 0 {
			break
		}
		b = stage.write(b)
	}
	return b
}

// A stage may hold a line, several events or the whole reply. Its last
// bytes still have to pass through every stage after it, in order.
func (s relayStages) flush(write func([]byte) (int, error)) error {
	for i, stage := range s {
		if b := s[i+1:].write(stage.flush()); len(b) != 0 {
			if _, err := write(b); err != nil {
				return err
			}
		}
	}
	return nil
}

// Grow a split reply by powers of two, regardless of the socket read
// sizes. A single write only needs space for the bytes it owns.
func appendReply(dst, p []byte) []byte {
	if n := len(dst) + len(p); n > cap(dst) && len(dst) != 0 {
		grown := make([]byte, len(dst), 1<<bits.Len(uint(n-1)))
		copy(grown, dst)
		dst = grown
	}
	return append(dst, p...)
}

// A relay edit reads complete events in a stream or the entire body once.
type relayEdit interface {
	relayStage
	whole([]byte) []byte
}

// All whole-reply edits share one read. Inputs are read-only: usage is
// measured on the upstream body, even if the client sees a rewritten one.
type replyBody struct {
	buf   []byte
	edits []func([]byte) []byte
}

func (r *replyBody) write(b []byte) []byte {
	r.buf = appendReply(r.buf, b)
	return nil
}

func (r *replyBody) flush() []byte {
	b := r.buf
	for _, edit := range r.edits {
		b = edit(b)
	}
	return b
}
