package gateway

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// stallVendor is a vendor over TLS whose replies begin with the
// assistant's role at once and say their text after stall(n), n being the
// request's number from 0: a stream stalled before its first token, as a
// busy connection's often is (uk.jent on Discord). It writes down the
// connection each request came on and each connection it was dialled.
type stallVendor struct {
	srv    *httptest.Server
	stall  func(n int) time.Duration
	refuse func(n int) int // a status the request is answered with at once, 0 for none
	dials  atomic.Int32
	mu     sync.Mutex
	warmed []string // the connections of the requests warm made
	warmup bool
	conns  []string
	protos []int
	closed map[string]bool
}

func newStallVendor(t *testing.T, h2 bool, stall func(n int) time.Duration) *stallVendor {
	v := &stallVendor{stall: stall, closed: map[string]bool{}}
	v.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		v.mu.Lock()
		if v.warmup {
			v.warmed = append(v.warmed, r.RemoteAddr)
			v.mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"id\":\"warm\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"warm\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		n := len(v.conns)
		v.conns = append(v.conns, r.RemoteAddr)
		v.protos = append(v.protos, r.ProtoMajor)
		v.mu.Unlock()
		if v.refuse != nil {
			if code := v.refuse(n); code != 0 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(code)
				fmt.Fprintf(w, `{"error":{"message":"refused try%d","type":"invalid_request_error"}}`, n)
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		fmt.Fprintf(w, "data: {\"id\":\"try%d\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\"}}]}\n\n", n)
		w.(http.Flusher).Flush()
		if d := v.stall(n); d > 0 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(d):
			}
		}
		fmt.Fprintf(w, "data: {\"id\":\"try%d\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"answer %d\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", n, n)
	}))
	v.srv.Config.ConnState = func(c net.Conn, st http.ConnState) {
		switch st {
		case http.StateNew:
			v.dials.Add(1)
		case http.StateClosed, http.StateHijacked:
			v.mu.Lock()
			v.closed[c.RemoteAddr().String()] = true
			v.mu.Unlock()
		}
	}
	v.srv.EnableHTTP2 = h2
	v.srv.StartTLS()
	t.Cleanup(v.srv.Close)
	trustVendor(t, v.srv)
	return v
}

// warm has s's connection to v up before the test asks anything: it asks
// model, unstalled, until two requests in a row came on one connection,
// and v numbers its requests and its dials from there. A try is let go
// FirstToken after it was asked, its dial and TLS handshake in that: on a
// loaded computer these alone took the second, the try let go never
// reached v, and the one asked again, waited for, was v's stalled first.
func (v *stallVendor) warm(t *testing.T, s *Server, model string) {
	t.Helper()
	v.mu.Lock()
	v.warmup = true
	v.mu.Unlock()
	for deadline := time.Now().Add(time.Minute); ; {
		if code, body := postAs(t, s, "", `{"model":"`+model+`","stream":true,"messages":[{"role":"user","content":"warm"}]}`); code != 200 || !strings.Contains(body, "warm") {
			t.Fatalf("warming %s: %d %s", model, code, body)
		}
		v.mu.Lock()
		n := len(v.warmed)
		up := n > 1 && v.warmed[n-1] == v.warmed[n-2]
		if up {
			v.warmup = false
			v.dials.Store(0)
		}
		v.mu.Unlock()
		if up {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no connection to %s kept: asked on %v", model, v.warmed)
		}
	}
}

func (v *stallVendor) asked() (conns []string, protos []int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.conns...), append([]int(nil), v.protos...)
}

func (v *stallVendor) isClosed(addr string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.closed[addr]
}

// stalledOn saves provider id, one key, its chat API on v.
func stalledOn(t *testing.T, id string, firstToken int, v *stallVendor) {
	t.Helper()
	p := provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k-" + id, Models: []string{"m"}, Chat: v.srv.URL + "/v1", FirstToken: firstToken}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
}

func TestSlowReplyStaysOnOneConnection(t *testing.T) {
	for _, h2 := range []bool{true, false} {
		t.Run(fmt.Sprintf("h2=%v", h2), func(t *testing.T) {
			fresh(t)
			v := newStallVendor(t, h2, func(int) time.Duration { return 1350 * time.Millisecond })
			stalledOn(t, "a", 1, v)
			s := New()
			v.warm(t, s, "a/m")
			code, body := postAs(t, s, "", `{"model":"a/m",`+streamHi)
			conns, protocols := v.asked()
			want := 1
			if h2 {
				want = 2
			}
			if code != 200 || !strings.Contains(body, "answer 0") || len(conns) != 1 || len(protocols) != 1 || protocols[0] != want {
				t.Fatalf("status %d %.250s connections %v protocols %v", code, body, conns, protocols)
			}
			if restedAny("a") {
				t.Fatal("slow first token put provider at rest")
			}
		})
	}
}
