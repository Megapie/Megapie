package provider

import (
	"errors"
	"io"
	"net/http"
	"sync/atomic"
)

// A request's body is held by the transport that sends it until its
// reply's body is closed: for a stream, the whole reply long. A body
// from bytes.NewReader, with the GetBody NewRequest makes for it, keeps
// every byte of the request alive that long; dozens of agents' long
// prompts streaming at once held hundreds of MB (#3383). SetBody's
// reader lets the bytes go once they are read, and its GetBody once
// LetGo says the request was answered.

// errLetGo is GetBody's error once the request was answered.
var errLetGo = errors.New("the request's body was let go once it was answered")

// heldBody is the bytes a request's GetBody reads again, until LetGo.
type heldBody struct{ b atomic.Pointer[[][]byte] }

// sentBody is one read of a request's body, which drops what it has
// read once it reaches the end. Close leaves it as it is: the transport
// may close it while another of its goroutines reads it.
type sentBody struct {
	h     *heldBody
	parts [][]byte
	at    int
}

func (s *sentBody) Read(p []byte) (int, error) {
	n := 0
	for len(s.parts) > 0 {
		b := s.parts[0]
		k := copy(p[n:], b[s.at:])
		s.at += k
		n += k
		if s.at < len(b) {
			return n, nil
		}
		s.parts = s.parts[1:]
		s.at = 0
	}
	s.parts = nil
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

func (s *sentBody) Close() error { return nil }

// SetBody sends the parts in order. GetBody can read the same bytes for
// a retry or redirect until LetGo. All readers share immutable parts.
func SetBody(req *http.Request, parts ...[]byte) {
	req.ContentLength = 0
	for _, b := range parts {
		req.ContentLength += int64(len(b))
	}
	if req.ContentLength == 0 {
		req.Body, req.GetBody = http.NoBody, func() (io.ReadCloser, error) { return http.NoBody, nil }
		return
	}
	h := &heldBody{}
	h.b.Store(&parts)
	req.Body = &sentBody{h: h, parts: parts}
	req.GetBody = func() (io.ReadCloser, error) {
		p := h.b.Load()
		if p == nil {
			return nil, errLetGo
		}
		return &sentBody{h: h, parts: *p}, nil
	}
}

// LetGo lets go of the bytes SetBody gave req once it was answered and
// nothing will ask it again; a body SetBody didn't give is left as it is.
func LetGo(req *http.Request) {
	if req == nil {
		return
	}
	if s, ok := req.Body.(*sentBody); ok {
		s.h.b.Store(nil)
	}
}
