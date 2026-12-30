package gateway

import (
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// heldModel answers only once let go (or its request is given up on),
// counting each ask and telling of it on arrived.
type heldModel struct {
	asks    atomic.Int32
	arrived chan struct{}
	let     chan struct{}
}

func (h *heldModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.ReadAll(r.Body)
	h.asks.Add(1)
	h.arrived <- struct{}{}
	select {
	case <-h.let:
	case <-r.Context().Done():
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, chatStreamOK)
}

// countedOK answers at once and counts its asks.
type countedOK struct{ asks atomic.Int32 }

func (c *countedOK) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.ReadAll(r.Body)
	c.asks.Add(1)
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, chatStreamOK)
}

func arrives(t *testing.T, a *heldModel, what string) {
	t.Helper()
	select {
	case <-a.arrived:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: a/m was not asked", what)
	}
}
