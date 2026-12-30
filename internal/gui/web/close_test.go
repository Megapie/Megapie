package web

import (
	"errors"
	"net"
	"net/http"
	"testing"
)

func TestImmediateCloseReleasesListener(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := Serve(l, http.NotFoundHandler())
	s.Close()
	if err := l.Close(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("listener still open after shutdown: %v", err)
	}
}

func TestLANRequiresLoopbackPort(t *testing.T) {
	held, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	_, port, _ := net.SplitHostPort(held.Addr().String())
	if ln, err := Listen("0.0.0.0:" + port); err == nil {
		ln.Close()
		t.Fatal("the local link of a LAN listener would lead to another program")
	}
}
