package gateway

import (
	"fmt"
	"io"
	"net/http"
	"slices"

	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestPlain5xxStaysOnSelectedAccount(t *testing.T) {
	for _, x := range []struct {
		name   string
		spares []string
		also   []string // accounts after acct-1 that refuse too
		differ bool     // each account says it in its own words
		cold   bool     // the provider answered nothing before
	}{
		{"one spare", []string{"b@example.com"}, nil, false, false},
		{"second would refuse before third", []string{"b@example.com", "c@example.com"}, []string{"acct-2"}, false, false},
		{"all would refuse", []string{"b@example.com"}, []string{"acct-2"}, false, false},
		{"individual message", []string{"b@example.com", "c@example.com"}, []string{"acct-2"}, true, false},
		{"cold", []string{"b@example.com", "c@example.com"}, []string{"acct-2"}, false, true},
	} {
		t.Run(x.name, func(t *testing.T) {
			codexSignedIn(t, x.spares...)
			if err := provider.SetRouting("codex", provider.Ordered); err != nil {
				t.Fatal(err)
			}
			var armed atomic.Bool
			var n atomic.Int32
			unavailable := func(w http.ResponseWriter) {
				if !armed.Load() {
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, sse(
						`data: {"type":"response.created","response":{"id":"r0","model":"gpt-5.5"}}`,
						`data: {"type":"response.output_text.delta","delta":"pong"}`,
						`data: {"type":"response.completed","response":{"id":"r0","usage":{"input_tokens":7,"output_tokens":1}}}`))
					return
				}
				k := n.Add(1)
				msg := "AIError AI服务异常"
				if x.differ {
					msg = fmt.Sprintf("upstream %c failed", 'a'+rune(k))
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				// a trace id of its own each time, as a vendor's has
				fmt.Fprintf(w, `{"error":{"message":"%s (trace_id: %032x)","type":"api_error"}}`, msg, 0xabc0+int(k))
			}
			var tried []string
			chatgptRefusing(t, &tried, unavailable, x.also...)
			s := New()
			if !x.cold {
				// another request answered: the provider is up
				if code, body := codexAskOn(s, `{"model":"gpt-5.5","stream":true,"input":"hello"}`); code != 200 {
					t.Fatalf("the first request: %d %s", code, body)
				}
			}
			tried = nil
			armed.Store(true)
			code, body := codexAskOn(s, `{"model":"gpt-5.5","stream":true,"input":"ping","tools":[{"type":"function","name":"x","parameters":{}}]}`)
			checkReply(t, code, body, 503, fmt.Sprintf("trace_id: %032x", 0xabc1))
			r := lastRoute(s)
			if !slices.Equal(tried, []string{"acct-1"}) || len(r.Tries) != 1 || r.Tries[0].Rest != nil || r.Tries[0].Status != 503 {
				t.Fatalf("tried %v: %+v", tried, r.Tries)
			}
			for _, user := range append([]string{"me@example.com"}, x.spares...) {
				checkNoAccountPenalty(t, "codex@"+user)
			}
		})
	}
}
