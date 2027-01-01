package library

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
)

// lineWriter writes a command server's messages to its stdin, a line each,
// whole and one at a time. A server at work on a call may read nothing until
// it is done with it, and a line past what the pipe holds waits for that.
type lineWriter struct {
	w    io.Writer
	turn chan struct{} // full while a line is being written
}

func newLineWriter(w io.Writer) *lineWriter {
	return &lineWriter{w: w, turn: make(chan struct{}, 1)}
}

// send writes b, a request, while ctx lasts. One whose turn hasn't come by
// then is never written, for the server not to do what nobody waits for any
// more, and that is the error. One being written then is written to its end,
// and is sent.
func (l *lineWriter) send(ctx context.Context, b []byte) error {
	select {
	case l.turn <- struct{}{}:
	case <-ctx.Done():
		return lateErr("it didn't answer in time")
	}
	wrote := make(chan error, 1)
	go func() {
		_, err := l.w.Write(append(slices.Clip(b), '\n'))
		<-l.turn
		wrote <- err
	}()
	select {
	case err := <-wrote:
		return err
	case <-ctx.Done():
		return nil
	}
}

// tell writes b, a message with no answer to wait for: a notification, or
// the answer to what the server asked. It is written however long the server
// takes to read it.
func (l *lineWriter) tell(b []byte) { _ = l.send(context.Background(), b) }

// maxReply is the longest message the router and the check take from a
// server.
const maxReply = 16 << 20

// tooLong is what request id is answered in place of a reply longer than
// most.
func tooLong(id json.RawMessage, most int) []byte {
	return rpcError(id, -32603, fmt.Sprintf("its answer is over %d MB, the most MegaPie takes", most>>20))
}

// serverLines scans the lines a server writes: on a command's stdout, a message
// each, or of an event stream. None longer than most is kept. A reply that
// long is one call's, and the stream every call's, so its line is given as
// that call's error (tooLong), and any other as an empty one.
func serverLines(r io.Reader, most int) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), most)
	var long *longLine // the line at hand, once it is longer than most
	sc.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if long == nil {
			if len(data) < most || bytes.IndexByte(data, '\n') >= 0 {
				return bufio.ScanLines(data, atEOF)
			}
			long = &longLine{}
		}
		part, _, ended := bytes.Cut(data, []byte("\n"))
		long.read(part)
		if !ended {
			return len(part), nil, nil
		}
		line := []byte{}
		if long.Method == "" && len(long.ID) > 0 {
			line = append(long.before, tooLong(long.ID, most)...)
		}
		long = nil
		return len(part) + 1, line, nil
	})
	return sc
}

// longLine is what a line tells of the message in it as it goes by: whose it
// is, wherever in the message that stands.
type longLine struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`

	before          []byte // the line up to the message: "data: " in an event stream
	member          []byte // the message's member at hand, to longMember
	depth           int    // how many objects and arrays that is in
	quoted, escaped bool
}

// longMember is more than a member that is an id or a method takes.
const longMember = 1 << 10

func (l *longLine) read(part []byte) {
	for _, c := range part {
		over := false
		switch {
		case l.escaped:
			l.escaped = false
		case l.quoted:
			l.escaped, l.quoted = c == '\\', c != '"'
		case c == '"':
			l.quoted = true
		case c == '{', c == '[':
			if l.depth++; l.depth == 1 {
				l.before, l.member = l.member, nil
				continue
			}
		case c == '}', c == ']':
			l.depth--
			over = l.depth == 0
		case c == ',':
			over = l.depth == 1
		}
		if over {
			// one cut at longMember isn't JSON, and says nothing
			_ = json.Unmarshal(slices.Concat([]byte("{"), l.member, []byte("}")), l)
			l.member = l.member[:0]
		} else if len(l.member) < longMember {
			l.member = append(l.member, c)
		}
	}
}
