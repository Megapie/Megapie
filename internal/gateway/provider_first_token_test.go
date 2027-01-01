package gateway

import (
	"context"

	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// slowKey answers a request sent with the key "slow" as slowStart does, its
// text only after wait, and any other key at once, counting each.
type slowKey struct {
	wait       time.Duration
	slow, fast atomic.Int32
}

func (b *slowKey) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "text/event-stream")
	if r.Header.Get("Authorization") != "Bearer slow" {
		b.fast.Add(1)
		io.WriteString(w, chatStreamOK)
		return
	}
	b.slow.Add(1)
	w.WriteHeader(200)
	io.WriteString(w, `data: {"id":"s","choices":[{"index":0,"delta":{"role":"assistant"}}]}`+"\n\n")
	w.(http.Flusher).Flush()
	select {
	case <-r.Context().Done():
		return
	case <-time.After(b.wait):
	}
	io.WriteString(w, `data: {"id":"s","choices":[{"index":0,"delta":{"content":"slow answer"},"finish_reason":"stop"}]}`+"\n\n"+"data: [DONE]\n\n")
}

func keyedOn(t *testing.T, id string, firstToken int, h http.Handler, keys ...string) {
	t.Helper()
	up := httptest.NewUnstartedServer(h)
	// no more of a body waits in its sockets than this: the system grows
	// what they hold by megabytes, sent as the gateway sees it (slowBody)
	up.Config.ConnState = func(c net.Conn, st http.ConnState) {
		if tcp, ok := c.(*net.TCPConn); ok && st == http.StateNew {
			tcp.SetReadBuffer(256 << 10)
		}
	}
	up.Start()
	t.Cleanup(up.Close)
	p := provider.Provider{ID: id, Name: strings.ToUpper(id), Key: keys[0], Models: []string{"m"}, Chat: up.URL + "/v1", Routing: provider.Ordered, FirstToken: firstToken}
	for _, k := range keys[1:] {
		p.Keys = append(p.Keys, provider.KeyAccount{Key: k})
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
}

// slowBody takes the body of a request sent with the key "slow" at a
// slow uplink's pace, two thirds of it over took and the rest at once,
// then answers it at once: what the sockets hold of it when the gateway
// has sent it all, up to 4 MB on the gateway's side, is in that rest, or
// taking it is time the vendor is slow in (#11602). A third of the way in,
// when stops is set, it takes no more of it until stops is closed (a
// server isn't told of a hang-up before it has read the body). Any other
// key is answered at once.
type slowBody struct {
	took           time.Duration
	blocked, stops chan struct{}
	slow, fast     atomic.Int32
}

func (b *slowBody) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	text := "from fast"
	if r.Header.Get("Authorization") == "Bearer slow" {
		b.slow.Add(1)
		text = "from slow"
		chunk := make([]byte, r.ContentLength/75+1)
		for i := range 50 {
			if b.stops != nil && i == 25 {
				close(b.blocked)
				<-b.stops
				return
			}
			if _, err := io.ReadFull(r.Body, chunk); err != nil && err != io.ErrUnexpectedEOF {
				break
			}
			time.Sleep(b.took / 50)
		}
		io.Copy(io.Discard, r.Body)
	} else {
		b.fast.Add(1)
		io.ReadAll(r.Body)
	}
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, `data: {"id":"s","choices":[{"index":0,"delta":{"role":"assistant","content":"`+text+`"},"finish_reason":"stop"}]}`+"\n\n"+"data: [DONE]\n\n")
}

func TestFirstTokenDoesntCountTheUpload(t *testing.T) {
	// over what the sockets of both sides hold
	body := `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"` + strings.Repeat("a word ", 16<<20/7) + `"}]}`
	t.Run("on its way", func(t *testing.T) {
		fresh(t)
		h := &slowBody{took: 9 * time.Second}
		keyedOn(t, "a", 3, h, "slow", "fast")
		code, out := postAs(t, New(), "", body)
		if code != 200 || !strings.Contains(out, "from slow") || h.slow.Load() != 1 || h.fast.Load() != 0 {
			t.Fatalf("%d %.300s (slow %d, fast %d)", code, out, h.slow.Load(), h.fast.Load())
		}
	})
	t.Run("stopped", func(t *testing.T) {
		fresh(t)
		h := &slowBody{took: time.Second, blocked: make(chan struct{}), stops: make(chan struct{})}
		keyedOn(t, "a", 3, h, "slow", "fast")
		defer close(h.stops)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		req := httptest.NewRequestWithContext(ctx, "POST", "/v1/chat/completions", strings.NewReader(body))
		rec := httptest.NewRecorder()
		done := make(chan struct{})
		handler := New().Handler()
		go func() { defer close(done); handler.ServeHTTP(rec, req) }()
		select {
		case <-h.blocked:
			cancel()
		case <-done:
			t.Fatalf("upload stopped before cancellation: %d", rec.Code)
		case <-time.After(8 * time.Second):
			t.Fatal("upload did not start")
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("client canceled but upload kept running")
		}
		if h.slow.Load() != 1 || h.fast.Load() != 0 || strings.Contains(rec.Body.String(), "from fast") {
			t.Fatalf("canceled upload: slow %d, fast %d", h.slow.Load(), h.fast.Load())
		}

	})
}

const streamHi = `"stream":true,"messages":[{"role":"user","content":"hi"}]}`

// A provider's own first-token time (GoForceX on X: "支持调整对应 provider
// 的超时等待时间"): a key slow to begin is let go before any of it reaches
// the agent and the provider's next key answers, through no group; the
// last key left is asked again once (uk.jent on Discord), then waited for;
// with none set, a slow key is waited for as before.
func TestSlowFirstTokenDoesNotChangeKeys(t *testing.T) {
	for _, keys := range [][]string{{"slow"}, {"slow", "fast"}} {
		fresh(t)
		h := &slowKey{wait: 1500 * time.Millisecond}
		keyedOn(t, "a", 1, h, keys...)
		s := New()
		code, body := postAs(t, s, "", `{"model":"a/m",`+streamHi)
		if code != 200 || !strings.Contains(body, "slow answer") || h.slow.Load() != 1 || h.fast.Load() != 0 || len(lastRoute(s).Tries) != 1 {
			t.Errorf("status %d %.180s slow %d fast %d", code, body, h.slow.Load(), h.fast.Load())
		}
	}
}

func TestProviderFirstTokenSaved(t *testing.T) {
	fresh(t)
	for _, c := range []struct{ in, want int }{{0, 0}, {30, 30}, {-5, 0}, {9999, provider.FirstTokenLongest}} {
		if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Chat: "https://example.invalid/v1", FirstToken: c.in}); err != nil {
			t.Fatal(err)
		}
		got, err := provider.Find("a")
		if err != nil || got.FirstToken != c.want {
			t.Fatalf("%d saved as %v, %v; want %d", c.in, got, err, c.want)
		}
	}
}
