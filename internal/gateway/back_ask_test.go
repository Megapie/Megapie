package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"

	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// unpaid1008 is what MiniMax Code's plugin answers for a model the
// account's plan hasn't (FarSignalX on X: a free account, MiniMax-M3.1-Flash).
const unpaid1008 = `{"type":"error","error":{"type":"permission_error","message":"model MiniMax-M3.1-Flash is not available to this MiniMax Code account (MiniMax 1008): MiniMax Code serves it with an M Plan (Go, Explore, Build or Scale). The account's other models are not affected."}}`

const outOfCredit = `{"error":{"message":"insufficient balance"}}`

// comeback is vendors told apart by the key they are asked with: each
// answers, refuses with a status, holds its requests, or begins to answer
// and holds the rest of it, as the test says.
type comeback struct {
	mu     sync.Mutex
	asked  map[string]int
	status map[string]int           // 0 answers
	held   map[string]chan struct{} // its requests are kept until it is closed
	midway map[string]chan struct{} // the first word is said, and the end once it is closed
}

func newComeback(t *testing.T) *comeback {
	t.Helper()
	fresh(t)
	v := &comeback{asked: map[string]int{}, status: map[string]int{}, held: map[string]chan struct{}{}, midway: map[string]chan struct{}{}}
	return v
}

func (v *comeback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Model  string
		Stream bool
	}
	json.NewDecoder(r.Body).Decode(&q)
	who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	v.mu.Lock()
	v.asked[who]++
	hold, midway := v.held[who], v.midway[who]
	v.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
	}
	v.mu.Lock()
	status := v.status[who]
	v.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case status == http.StatusForbidden:
		w.WriteHeader(status)
		io.WriteString(w, unpaid1008)
	case status == http.StatusPaymentRequired:
		w.WriteHeader(status)
		io.WriteString(w, outOfCredit)
	case status != 0:
		w.WriteHeader(status)
		io.WriteString(w, `{"error":{"message":"slow down"}}`)
	case strings.HasSuffix(r.URL.Path, "/embeddings"):
		io.WriteString(w, `{"object":"list","model":"m","data":[{"object":"embedding","index":0,"embedding":[0.1]}],"usage":{"prompt_tokens":1,"total_tokens":1}}`)
	case strings.HasSuffix(r.URL.Path, "/images/generations"):
		io.WriteString(w, `{"created":1,"data":[{"b64_json":"iVBORw0KGgo="}]}`)
	case strings.HasSuffix(r.URL.Path, "/systemone"):
		io.WriteString(w, `{"model":"m","answers":{"intent":{"type":"choice","choice":"bug","confidence":0.9}},"usage":{"input_tokens":1,"output_tokens":1}}`)
	default:
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"id":"c","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"from `+who+`"}}]}`+"\n\n")
		if midway != nil {
			w.(http.Flusher).Flush()
			select {
			case <-midway:
			case <-r.Context().Done():
				return
			}
		}
		fmt.Fprint(w, `data: {"id":"c","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}
}

// closes keeps a channel in m for who, closed by the func returned, or as
// the test ends.
func (v *comeback) closes(t *testing.T, m map[string]chan struct{}, who string) func() {
	ch := make(chan struct{})
	v.mu.Lock()
	m[who] = ch
	v.mu.Unlock()
	end := sync.OnceFunc(func() {
		v.mu.Lock()
		if m[who] == ch {
			delete(m, who)
		}
		v.mu.Unlock()
		close(ch)
	})
	t.Cleanup(end)
	return end
}

func (v *comeback) hold(t *testing.T, who string) func() { return v.closes(t, v.held, who) }

func (v *comeback) answers(who string, status int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.status[who] = status
}

func (v *comeback) times(who ...string) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	n := 0
	for _, w := range who {
		n += v.asked[w]
	}
	return n
}

func TestGroupRefusalDoesNotProbeOtherKeys(t *testing.T) {
	for _, status := range []int{402, 403, 429} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			v := newComeback(t)
			serveOn(t, "mini", "k1", []string{"m"}, v, "k2", "k3")
			serveOn(t, "other", "sk-other", []string{"m"}, v)
			change(t, "mini", func(p *provider.Provider) { p.Routing = provider.Ordered })
			orderedTestGroup(t, "m", "mini/m", "other/m")
			s := New()
			v.answers("k1", status)
			for turn := range 3 {
				code, body := postAs(t, s, "", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"q"}]}`)
				want := map[int]string{402: outOfCredit, 403: unpaid1008, 429: `{"error":{"message":"slow down"}}`}[status]
				if code != status || body != want || v.times("k1") != turn+1 || v.times("k2", "k3", "sk-other") != 0 {
					t.Fatalf("turn %d: %d %s, tried %+v", turn, code, body, lastRoute(s).Tries)
				}
			}
			v.answers("k1", 0)
			end := v.closes(t, v.midway, "k1")
			var a heldAsks
			a.send(t, s, "auto/m", "concurrent", 8)
			within(t, "all eight reach the first key", func() bool { return v.times("k1") == 11 })
			end()
			if a.from(t, "k1") != 8 || v.times("k2", "k3", "sk-other") != 0 {
				t.Fatal("a previous refusal moved another request")
			}
		})
	}
}
func priorRefusal(key string, r Rest) {
	restingUntil.Lock()
	defer restingUntil.Unlock()
	r.Key = key
	r.Until = time.Now().Add(-time.Second)
	restingUntil.m[key], restingUntil.note[key] = r.Until, r
}

func (v *comeback) refusedMini(t *testing.T, s *Server) int {
	t.Helper()
	v.answers("k1", 403)
	for range 3 {
		if code, body := postAs(t, s, "", `{"model":"mini/m","stream":true,"messages":[{"role":"user","content":"q"}]}`); code != 403 {
			t.Fatalf("%d %.200s", code, body)
		}
	}
	before := v.times("k1")
	if before != 3 || s.resting("mini") {
		t.Fatalf("three turns got %d calls, resting=%v", before, s.resting("mini"))
	}
	return before
}

func TestConcurrentTurnsAreIndependentAfterRefusal(t *testing.T) {
	for _, status := range []int{403, 0} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			v := newComeback(t)
			serveOn(t, "mini", "k1", []string{"m"}, v)
			s := New()
			before := v.refusedMini(t, s)
			let := v.hold(t, "k1")
			var a heldAsks
			a.send(t, s, "mini/m", "waits", 6)
			within(t, "all six sent", func() bool { return v.times("k1") == before+6 })
			v.answers("k1", status)
			let()
			a.wg.Wait()
			want, asked := "403", 6
			if status == 0 {
				want, asked = "200", 6
			}
			for _, g := range a.got {
				if !strings.HasPrefix(g, want) {
					t.Errorf("one was answered %.200s, want %s", g, want)
				}
			}
			if n := v.times("k1") - before; n != asked {
				t.Errorf("asked %d times, want %d", n, asked)
			}
		})
	}
}

func TestSlowAndCanceledTurnsDoNotHoldOthers(t *testing.T) {
	back := func(t *testing.T) (*comeback, *Server, int) {
		v := newComeback(t)
		serveOn(t, "mini", "k1", []string{"m"}, v)
		s := New()
		v.answers("k1", 403)
		v.refusedMini(t, s)
		v.answers("k1", 0)
		return v, s, v.times("k1")
	}
	t.Run("slow", func(t *testing.T) {
		v, s, n := back(t)
		let := v.hold(t, "k1")
		var a heldAsks
		a.send(t, s, "mini/m", "waits", 4)
		within(t, "all sent though the first is still out", func() bool { return v.times("k1") == n+4 })
		let()
		a.from(t, "k1")
	})
	t.Run("gone", func(t *testing.T) {
		v, s, n := back(t)
		let := v.hold(t, "k1")
		ctx, leave := context.WithCancel(t.Context())
		gone := make(chan struct{})
		go func() {
			defer close(gone)
			req := httptest.NewRequestWithContext(ctx, "POST", "/v1/chat/completions", strings.NewReader(`{"model":"mini/m","stream":true,"messages":[{"role":"user","content":"leaves"}]}`))
			s.Handler().ServeHTTP(httptest.NewRecorder(), req)
		}()
		within(t, "it asks", func() bool { return v.times("k1") == n+1 })
		var a heldAsks
		a.send(t, s, "mini/m", "waits", 3)
		within(t, "four independent calls", func() bool { return v.times("k1") == n+4 })
		leave()
		<-gone
		if v.times("k1") != n+4 {
			t.Fatal("cancellation repeated a request")
		}
		let()
		a.from(t, "k1")
	})
}

func TestExpiredRefusalDoesNotElectAProbe(t *testing.T) {
	for i, r := range []Rest{{Why: failCredit, By: "backoff", Status: 402},
		{Why: failQuota, By: "backoff", Status: 429},
		{Why: failRestricted, Status: 403},
		{Why: failVerify, Status: 403},
		{Why: failOther, By: "backoff", Status: 403},
		{Why: failOther, By: "backoff", Status: 404},
		{Why: failOther, By: "backoff", Status: 500},
		{Why: failQuota, By: "resets", Status: 429},
		{Why: failCredit, By: "retry-after", Status: 402},
		{Why: failQuota, By: "window", Status: 429},
		{Why: failRate, By: "backoff", Status: 429},
	} {
		t.Run(fmt.Sprint(i, r.Why), func(t *testing.T) {
			v := newComeback(t)
			serveOn(t, "mini", "k1", []string{"m"}, v, "k2")
			change(t, "mini", func(p *provider.Provider) { p.Routing = provider.Ordered })
			s := New()
			priorRefusal("mini#"+provider.KeyID("k1"), r)
			let := v.hold(t, "k1")
			var a heldAsks
			a.send(t, s, "mini/m", "first", 1)
			within(t, "first reached k1", func() bool { return v.times("k1") == 1 })
			a.send(t, s, "mini/m", "next", 3)
			within(t, "all sent", func() bool { return v.times("k1", "k2") == 4 })
			let()
			if n := a.from(t, "k1"); n != 4 || v.times("k2") != 0 {
				t.Errorf("got %d selected key replies, %d other calls", n, v.times("k2"))
			}
		})
	}
}

func TestExpiredBalanceRefusalDoesNotChangeSideRequests(t *testing.T) {
	for _, c := range []struct{ name, path, body string }{
		{"embeddings", "/v1/embeddings", `{"model":"mini/m","input":"hi"}`},
		{"images", "/v1/images/generations", `{"model":"mini/gpt-image-2","prompt":"a MegaPie"}`},
		{"decide", "/v1/systemone", `{"model":"mini/m","state":{"message":"hi"},"questions":{"intent":{"type":"choice"}}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newComeback(t)
			serveOn(t, "mini", "k1", []string{"m", "gpt-image-2"}, v, "k2")
			change(t, "mini", func(p *provider.Provider) {
				p.Routing = provider.Ordered
				if c.name == "decide" {
					p.Decide, p.Chat = p.Chat, ""
				}
			})
			s := New()
			priorRefusal("mini#"+provider.KeyID("k1"), Rest{Why: failCredit, By: "backoff", Status: 402})
			ask := func() string {
				code, raw := postJSON(t, s, c.path, c.body)
				return fmt.Sprintf("%d %.200s", code, raw)
			}
			let := v.hold(t, "k1")
			done := make(chan string, 3)
			go func() { done <- ask() }()
			within(t, "one asks", func() bool { return v.times("k1") == 1 })
			others := make(chan string, 3)
			for range 3 {
				go func() { others <- ask() }()
			}
			within(t, "four calls sent", func() bool { return v.times("k1", "k2") == 4 })
			let()
			for range 3 {
				if got := <-others; !strings.HasPrefix(got, "200") {
					t.Fatal(got)
				}
			}
			if v.times("k1") != 4 || v.times("k2") != 0 {
				t.Errorf("k1=%d k2=%d", v.times("k1"), v.times("k2"))
			}
			if got := <-done; !strings.HasPrefix(got, "200") {
				t.Errorf("the one that asked: %s", got)
			}
			// answered, it is back for every one, together too
			let = v.hold(t, "k1")
			for range 3 {
				go func() { done <- ask() }()
			}
			within(t, "all ask it", func() bool { return v.times("k1") == 7 })
			let()
			for range 3 {
				if got := <-done; !strings.HasPrefix(got, "200") {
					t.Errorf("back: %s", got)
				}
			}
		})
	}
}
