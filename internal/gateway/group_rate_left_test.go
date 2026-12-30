package gateway

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// rateUp counts the requests an upstream took, and rateUp each with
// status and body, or a reply when status is 0.
type rateUp struct {
	sync.Mutex
	n      int
	status int
	body   string
}

func (a *rateUp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.ReadAll(r.Body)
	a.Lock()
	a.n++
	status, body := a.status, a.body
	a.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if status != 0 {
		w.WriteHeader(status)
		io.WriteString(w, body)
		return
	}
	io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"answered"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":5}}`)
}

func (a *rateUp) asked() int {
	a.Lock()
	defer a.Unlock()
	return a.n
}

const tooMany = `{"error":{"message":"Too many requests"}}`

// hangUp counts the requests it took and closes each connection without
// a word, as a vendor gone away does.
type hangUp struct{ n atomic.Int32 }

func (h *hangUp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.n.Add(1)
	// read whole first, or a close before the body went out is resent as
	// never sent (replayable), not a vendor gone away (#9903)
	io.Copy(io.Discard, r.Body)
	if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
		c.Close()
	}
}

// lateFirst answers a streamed request only after a while, or when it is
// let go.
type lateFirst struct{ n atomic.Int32 }

func (h *lateFirst) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.n.Add(1)
	// read whole, so the server sees the try let go and ends it
	io.Copy(io.Discard, r.Body)
	select {
	case <-time.After(5 * time.Second):
	case <-r.Context().Done():
	}
}

// A provider asked by name, with one key, has nobody left out: its 429
// reaches the agent once its own retries are spent, as before.
func TestSingleProviderRateLimitStillReachesTheAgent(t *testing.T) {
	fresh(t)
	pause := retryPause
	retryPause = time.Millisecond
	t.Cleanup(func() { retryPause = pause })
	a := &rateUp{status: http.StatusTooManyRequests, body: tooMany}
	serveOn(t, "a", "ka", []string{"x"}, a)
	b := &rateUp{}
	serveOn(t, "b", "kb", []string{"x"}, b)
	code, body := postAs(t, New(), "", `{"model":"a/x","messages":[{"role":"user","content":"hi"}]}`)
	if code != http.StatusTooManyRequests || !strings.Contains(body, "Too many requests") || b.asked() != 0 {
		t.Fatalf("a/x rate limited: %d %s, b asked %d", code, body, b.asked())
	}
}
