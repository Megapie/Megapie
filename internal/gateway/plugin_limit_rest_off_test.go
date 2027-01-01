package gateway

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
)

func TestPluginLegacyRestSettingCannotRetry(t *testing.T) {
	var failing atomic.Int32
	var mu sync.Mutex
	asked := map[string]int{} // the key the plugin sent → times asked
	failing.Store(1)
	pid := besideFake(t, "fakeco", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		mu.Lock()
		asked[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]++
		mu.Unlock()
		if failing.Load() == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"Too many requests, please try again later","type":"rate_limit_error"}}`)
			return
		}
		// a plugin's account is asked for a stream
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"id":"c","object":"chat.completion.chunk","model":"fake-1","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":null}]}`+"\n\n")
		io.WriteString(w, `data: {"id":"c","object":"chat.completion.chunk","model":"fake-1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := plugin.APIKey(ctx, "fakeco", 0, nil, "k2", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}
	set := func(off bool) {
		t.Helper()
		p, err := provider.Find(pid)
		if err != nil {
			t.Fatal(err)
		}
		if !p.TakesLimitRestOff() {
			t.Fatalf("%s isn't offered the switch", pid)
		}
		q := *p
		q.LimitRestOff = off
		if err := provider.Save(q); err != nil {
			t.Fatal(err)
		}
		if p, _ := provider.Find(pid); p == nil || !p.IsPlugin() || p.LimitRestOff != off {
			t.Fatalf("saved %v, read back %+v", off, p)
		}
	}
	rests := func() int {
		restingUntil.Lock()
		defer restingUntil.Unlock()
		return len(restingUntil.m)
	}
	took := func() map[string]int {
		mu.Lock()
		defer mu.Unlock()
		n := asked
		asked = map[string]int{}
		return n
	}
	s := New()
	req := `{"model":"` + pid + `/fake-1","messages":[{"role":"user","content":"hi"}]}`

	for _, off := range []bool{true, false} {
		set(off)
		failing.Store(1)
		for i := range 3 {
			if i == 2 {
				failing.Store(0)
			}
			code, body := sendTo(s, "/v1/chat/completions", req)
			if i < 2 {
				if code != http.StatusTooManyRequests || body != `{"error":{"message":"Too many requests, please try again later","type":"rate_limit_error"}}` {
					t.Fatalf("off=%v request %d: %d %s", off, i, code, body)
				}
			} else {
				checkReply(t, code, body, http.StatusOK, `"hi"`)
			}
			if n := rests(); n != 0 {
				t.Fatalf("off=%v request %d: %d rests", off, i, n)
			}
			if n := took(); len(n) != 1 || n["k1"] != 1 {
				t.Fatalf("off=%v request %d: %v", off, i, n)
			}
		}
	}
}
