package gateway

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stallClosingConn struct {
	net.Conn
	closing chan struct{}
	release chan struct{}
}

func (c *stallClosingConn) Close() error {
	close(c.closing)
	<-c.release
	return c.Conn.Close()
}

type stallCloseTransport func(*http.Request) (*http.Response, error)

func (f stallCloseTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestStalledUploadWaitsForConnectionCloseWithoutResending(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c := &stallClosingConn{Conn: a, closing: make(chan struct{}), release: make(chan struct{})}
	var once sync.Once
	release := func() { once.Do(func() { close(c.release) }) }
	var calls atomic.Int32
	retried := make(chan struct{})
	retryErr := errors.New("retry reached a new connection")
	g := stallGuard{next: stallCloseTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		if calls.Add(1) > 1 {
			close(retried)
			return nil, retryErr
		}
		httptrace.ContextClientTrace(r.Context()).GotConn(httptrace.GotConnInfo{Conn: c})
		go r.Body.(*stallBody).fire(0)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://vendor/", strings.NewReader("body"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := g.RoundTrip(req); done <- err }()
	defer release()
	select {
	case <-c.closing:
	case <-ctx.Done():
		t.Fatal("stalled connection was not closed")
	}
	select {
	case err := <-done:
		t.Fatalf("stall returned before close completed: %v", err)
	case <-retried:
		t.Fatal("retried while the connection was closing")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	select {
	case <-retried:
		t.Fatal("retried after the connection closed")
	case err := <-done:
		var stalled errUploadStalled
		if !errors.As(err, &stalled) || calls.Load() != 1 {
			t.Fatalf("got %v after %d calls, want one stalled upload", err, calls.Load())
		}
	case <-ctx.Done():
		t.Fatal("request did not return its upload error after close")
	}
}
