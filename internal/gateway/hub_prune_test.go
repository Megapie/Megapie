package gateway

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// heldHub holds maintenance until released.
type heldHub struct {
	fakeHub
	entered chan struct{}
	release chan struct{}
	running atomic.Bool
}

func (h *heldHub) Maintain(ctx context.Context) {
	h.running.Store(true)
	close(h.entered)
	<-ctx.Done()
	<-h.release
	h.running.Store(false)
}

func TestGatewayEndEndsHubPruner(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", freeAddr(t))
	h := &heldHub{entered: make(chan struct{}), release: make(chan struct{})}
	gw := withHub(h)
	stop, done := listening(t, gw)
	select {
	case <-h.entered:
	case <-time.After(10 * time.Second):
		stop()
		close(h.release)
		<-done
		t.Fatal("hub maintenance never started")
	}
	stop()
	select {
	case <-done:
		close(h.release)
		t.Fatal("the gateway ended while hub maintenance was still running")
	case <-time.After(time.Second):
	}
	close(h.release)
	<-done
	if h.running.Load() {
		t.Error("the pruner still ran after the gateway ended")
	}
}
