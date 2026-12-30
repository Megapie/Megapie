package gateway

import (
	"bytes"
	"cmp"
	"io"
	"net/http"
	"sync"

	"github.com/tidwall/gjson"
)

const servedReplyLimit = 1 << 20

// servedModelCheck hears the replies the ChatGPT backend gives one check call.
type servedModelCheck struct {
	mu   sync.Mutex
	last *servedReply // the last answer's, nil when it isn't the backend's
}

// servedReply is a reply's body, what is read of it kept.
type servedReply struct {
	io.ReadCloser
	h    *servedModelCheck
	head string // the model its header named (servedHeader)
	got  []byte
}

func (r *servedReply) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.h.mu.Lock()
	r.got = append(r.got, p[:min(n, servedReplyLimit-len(r.got))]...)
	r.h.mu.Unlock()
	return n, err
}

func (h *servedModelCheck) answered(req *http.Request, res *http.Response) {
	if req.Method != http.MethodPost || res.Body == nil {
		return
	}
	var r *servedReply
	if atChatGPT(req.URL) {
		r = &servedReply{ReadCloser: res.Body, h: h, head: servedHeader(res.Header)}
		res.Body = r
	}
	h.mu.Lock()
	h.last = r
	h.mu.Unlock()
}

// named is the model the backend said it ran the call on, in its header or
// a stream event's headers (servedInEvent), "" when it said none. The
// reply's own model field is not that: it repeats the model asked for.
func (h *servedModelCheck) named() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.last == nil {
		return ""
	}
	m := h.last.head
	for line := range bytes.Lines(h.last.got) {
		data, ok := bytes.CutPrefix(line, []byte("data:"))
		if !ok || !bytes.Contains(data, []byte(`"headers"`)) || !gjson.ValidBytes(data) {
			continue
		}
		// the events a call's record reads it in (sniff.go)
		if k := gjson.GetBytes(data, "type").String(); k == "response.metadata" || k == "response.created" {
			m = cmp.Or(servedInEvent(data), m)
		}
	}
	return m
}
