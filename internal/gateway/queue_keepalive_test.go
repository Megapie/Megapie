package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

var queueAsks = []struct{ name, path, body string }{
	{"chat", "/v1/chat/completions", `{"model":"q/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
	{"responses", "/v1/responses", `{"model":"q/m","stream":true,"input":"hi"}`},
	{"messages", "/v1/messages", `{"model":"q/m","stream":true,"max_tokens":50,"messages":[{"role":"user","content":"hi"}]}`},
}

const queuedError = `{"error":{"type":"api_error","message":"the vendor is overloaded"}}`

type streamVendor struct {
	calls    atomic.Int32
	block    chan struct{}
	fail     bool
	answered atomic.Bool
}

func (v *streamVendor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.Copy(io.Discard, r.Body)
	if v.calls.Add(1) == 1 {
		if v.block != nil {
			select {
			case <-v.block:
			case <-r.Context().Done():
				return
			}
		}
	} else {
		if v.block != nil {
			time.Sleep(1250 * time.Millisecond)
		}
		v.answered.Store(true)
		if v.fail {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "19")
			w.WriteHeader(500)
			io.WriteString(w, queuedError)
			return
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	switch {
	case strings.HasSuffix(r.URL.Path, "/messages"):
		io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"m\",\"content\":[],\"usage\":{\"input_tokens\":3,\"output_tokens\":0}}}\n\n"+
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"+
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"queued ok\"}}\n\n"+
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n"+
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n"+
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	case strings.HasSuffix(r.URL.Path, "/responses"):
		io.WriteString(w, quietCreated+quietDelta("queued ok")+quietDone)
	default:
		io.WriteString(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"queued ok\"}}]}\n\n"+
			"data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"total_tokens\":5}}\n\n"+
			"data: [DONE]\n\n")
	}
}

func queueGateway(t *testing.T, v *streamVendor, set func(*provider.Provider)) string {
	t.Helper()
	fresh(t)
	oldStreamSetting(t)
	up := httptest.NewServer(v)
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "q", Name: "Queued", Key: "k", Models: []string{"m"}, Chat: up.URL + "/v1", Responses: up.URL + "/v1", Anthropic: up.URL}
	set(&p)
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	gw := httptest.NewServer(lanGuard(New().Handler()))
	t.Cleanup(gw.Close)
	return gw.URL
}

func queuePost(gw, path, body string) (*http.Response, error) {
	return (&http.Client{Timeout: 15 * time.Second}).Post(gw+path, "application/json", strings.NewReader(body))
}

func queuedResult(t *testing.T, gw, path, body string, v *streamVendor, want int) string {
	t.Helper()
	res, err := queuePost(gw, path, body)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if want != 429 && !v.answered.Load() {
		t.Fatal("received headers before the queued request had an upstream response")
	}
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	if res.StatusCode != want || strings.Contains(got, ": keepalive") {
		t.Fatalf("queued request returned %d %q, want HTTP %d", res.StatusCode, got, want)
	}
	switch want {
	case 200:
		if !strings.Contains(got, "queued ok") || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			t.Errorf("stream %q", got)
		}
	case 500:
		if got != queuedError || res.Header.Get("Retry-After") != "19" {
			t.Errorf("upstream error changed: %v %q", res.Header, got)
		}
	case 429:
		if res.Header.Get("Retry-After") == "" || !strings.Contains(got, `"error"`) || v.calls.Load() != 1 {
			t.Errorf("queue limit: %v %q calls %d", res.Header, got, v.calls.Load())
		}
	}
	return got
}

func TestStreamWaitingForRPM(t *testing.T) {
	for _, a := range queueAsks {
		t.Run(a.name, func(t *testing.T) {
			const minute = 1500 * time.Millisecond
			shortMinute(t, minute, time.Minute)
			v := &streamVendor{}
			gw := queueGateway(t, v, func(p *provider.Provider) { p.MaxRPM = 1 })
			start := time.Now()
			res, err := queuePost(gw, a.path, a.body)
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if res.StatusCode != 200 {
				t.Fatalf("first request returned %d", res.StatusCode)
			}
			queuedResult(t, gw, a.path, a.body, v, 200)
			if time.Since(start) < minute/2 || v.calls.Load() != 2 {
				t.Fatalf("sent %d requests in %v", v.calls.Load(), time.Since(start))
			}
		})
	}
}

func TestStreamWaitingForSlot(t *testing.T) {
	for _, a := range queueAsks {
		for _, tc := range []struct {
			name   string
			status int
		}{{"success", 200}, {"error", 500}, {"timeout", 429}} {
			t.Run(a.name+"/"+tc.name, func(t *testing.T) {
				v := &streamVendor{block: make(chan struct{}), fail: tc.status == 500}
				gw := queueGateway(t, v, func(p *provider.Provider) { p.MaxConcurrency = new(1); p.QueueWait = 2 })
				free := sync.OnceFunc(func() { close(v.block) })
				defer free()
				done := make(chan error, 1)
				go func() {
					res, err := queuePost(gw, a.path, a.body)
					if err == nil {
						_, err = io.Copy(io.Discard, res.Body)
						res.Body.Close()
						if res.StatusCode != 200 {
							t.Errorf("first request returned %d", res.StatusCode)
						}
					}
					done <- err
				}()
				within(t, "first request at vendor", func() bool { return v.calls.Load() == 1 })
				if tc.status != 429 {
					timer := time.AfterFunc(1250*time.Millisecond, free)
					defer timer.Stop()
				}
				got := queuedResult(t, gw, a.path, a.body, v, tc.status)
				if tc.status == 429 && !strings.Contains(got, "requests at once is its limit") {
					t.Errorf("missing queue limit: %s", got)
				}
				free()
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if tc.status != 429 && v.calls.Load() != 2 {
					t.Errorf("upstream requests %d", v.calls.Load())
				}
			})
		}
	}
}

func TestQueuedBrieflyStill429(t *testing.T) {
	shortMinute(t, 10*time.Second, 50*time.Millisecond)
	v := &streamVendor{}
	gw := queueGateway(t, v, func(p *provider.Provider) { p.MaxRPM = 1 })
	a := queueAsks[0]
	res, err := queuePost(gw, a.path, a.body)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("first request returned %d", res.StatusCode)
	}
	queuedResult(t, gw, a.path, a.body, v, 429)
}
