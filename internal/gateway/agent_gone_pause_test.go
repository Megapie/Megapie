package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func TestAgentGoneDuringUpstreamRequest(t *testing.T) {
	for _, group := range []bool{false, true} {
		name := "direct"
		if group {
			name = "group"
		}
		t.Run(name, func(t *testing.T) {
			fresh(t)
			var sends atomic.Int32
			started, closed := make(chan struct{}), make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				if sends.Add(1) != 1 {
					w.WriteHeader(503)
					return
				}
				close(started)
				select {
				case <-r.Context().Done():
					close(closed)
				case <-time.After(5 * time.Second):
					t.Error("client cancellation did not reach upstream")
				}
			}))
			t.Cleanup(srv.Close)
			model := "a/m"
			for _, id := range []string{"a", "b"} {
				if err := provider.Save(provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k", Models: []string{"m"}, Anthropic: srv.URL}); err != nil {
					t.Fatal(err)
				}
			}
			if group {
				orderedTestGroup(t, "m", "a/m", "b/m")
				model = "auto/m"
			}
			s := New()
			gw := httptest.NewServer(s.Handler())
			t.Cleanup(gw.Close)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, "POST", gw.URL+"/v1/messages",
				strings.NewReader(`{"model":"`+model+`","max_tokens":10,"stream":true,"messages":[{"role":"user","content":"hi"}]}`))
			req.Header.Set("Content-Type", "application/json")
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				if res, err := http.DefaultClient.Do(req); err == nil {
					io.Copy(io.Discard, res.Body)
					res.Body.Close()
				}
			}()
			// every candidate has failed once: magpie is in its pause
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("request never reached upstream")
			}
			cancel()
			<-ended
			select {
			case <-closed:
			case <-time.After(5 * time.Second):
				t.Fatal("upstream still open")
			}
			// the route ends at once, not when the pause would have
			var r Route
			for wait := time.Now().Add(time.Second); ; time.Sleep(5 * time.Millisecond) {
				s.trace.mu.Lock()
				r = *s.trace.routes[len(s.trace.routes)-1]
				r.Tries = append([]Try{}, r.Tries...)
				s.trace.mu.Unlock()
				if r.Done || time.Now().After(wait) {
					break
				}
			}
			if n := sends.Load(); n != 1 || len(r.Tries) != 1 {
				t.Fatalf("after cancellation: %d upstream calls and %d attempts", n, len(r.Tries))
			}
			if !r.Done || r.Status != 499 {
				t.Fatalf("route done %v status %d, want done 499", r.Done, r.Status)
			}
			for _, tr := range r.Tries {
				if !tr.Done {
					t.Errorf("a try still in flight: %+v", tr)
				}
			}
			if last := r.Tries[0]; last.Status != 499 || last.Again != 0 || last.Replan != 0 {
				t.Fatalf("canceled attempt: %+v", last)
			}
		})
	}
}
