package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
)

// Command Code's own answers to x-cmd-zdr: 1 for a model no Zero Data
// Retention upstream serves, as they came on 2026-10-19 for
// poolside/laguna-s-2.1-free (magpie-community/plugins#246, its
// zdr.test.mjs): the Provider API's 422, and the 400 the plugin makes of
// Go's /alpha/generate error line.
const (
	zdrProvider422 = `{"error":{"message":"This model has no zero-data-retention upstream. Remove the x-cmd-zdr header or choose a different model.","type":"invalid_request_error","code":"cmd_zdr_no_providers"}}`
	zdrGo400       = `{"error":{"message":"This model has no zero-data-retention upstream. Disable CMD_ZDR or pick a different model.","type":"cmd_zdr_no_providers","code":400}}`
)

// noneRested says nothing of the provider id rests or has a failure
// counted against it.
func noneRested(t *testing.T, id string) {
	t.Helper()
	restingUntil.Lock()
	for k, until := range restingUntil.m {
		if strings.HasPrefix(k, id) && time.Now().Before(until) {
			t.Errorf("%s rests until %s", k, until)
		}
	}
	restingUntil.Unlock()

}

func TestCommandCodeZDRRefusalRestsNothing(t *testing.T) {
	for _, x := range []struct {
		name, body string
		status     int
	}{
		{"provider api", zdrProvider422, 422},
		{"go", zdrGo400, 400},
	} {
		t.Run(x.name, func(t *testing.T) {
			var mu sync.Mutex
			zdr := true
			var asked []string
			movedFake(t, "commandcode-plan", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.ReadAll(r.Body)
				mu.Lock()
				on := zdr
				asked = append(asked, r.Header.Get("Authorization"))
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				if on {
					w.WriteHeader(x.status)
					io.WriteString(w, x.body)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, `data: {"id":"c","object":"chat.completion.chunk","model":"fake-1","choices":[{"index":0,"delta":{"role":"assistant","content":"from commandcode"},"finish_reason":null}]}`+"\n\n")
				io.WriteString(w, `data: {"id":"c","object":"chat.completion.chunk","model":"fake-1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			}))
			// a second Command Code account: the switch is the provider's,
			// so it is sent the same header
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if _, err := plugin.APIKey(ctx, "commandcode-plan", 0, nil, "k2", plugin.NewAccount); err != nil {
				t.Fatal(err)
			}
			if _, err := plugin.Providers(ctx); err != nil {
				t.Fatal(err)
			}
			if p, err := provider.Find("commandcode-plan"); err != nil || len(p.AlsoOn()) != 1 {
				t.Fatalf("Find = %+v, %v", p, err)
			}
			b := &scripted{replies: []reply{{200, "", chatOK}, {200, "text/event-stream", chatStreamOK}}}
			up := httptest.NewServer(b)
			t.Cleanup(up.Close)
			if err := provider.Save(provider.Provider{ID: "b", Name: "B", Key: "kb", Chat: up.URL + "/v1", Models: []string{"fake-1"}}); err != nil {
				t.Fatal(err)
			}
			orderedTestGroup(t, "fake-1", "commandcode-plan/fake-1", "b/fake-1")
			s := New()
			reset := func() {
				mu.Lock()
				asked = nil
				mu.Unlock()
			}
			n := func() int {
				mu.Lock()
				defer mu.Unlock()
				return len(asked)
			}

			// alone: one account asked, the agent has Command Code's words
			code, body := postAs(t, s, "", `{"model":"commandcode-plan/fake-1","messages":[{"role":"user","content":"hi"}]}`)
			if code != x.status || !strings.Contains(body, "no zero-data-retention upstream") || n() != 1 {
				t.Fatalf("alone: %d %s (asked %d)", code, body, n())
			}
			noneRested(t, "commandcode-plan")

			reset()
			code, body = postAs(t, s, "", `{"model":"auto/fake-1","messages":[{"role":"user","content":"hi"}]}`)
			if code != x.status || !strings.Contains(body, "no zero-data-retention upstream") || n() != 1 || b.n != 0 {
				t.Fatalf("group: %d %s (commandcode %d, b %d)", code, body, n(), b.n)
			}
			r := s.trace.routes[len(s.trace.routes)-1]
			if len(r.Tries) != 1 || r.Tries[0].Status != x.status || r.Tries[0].Rest != nil {
				t.Fatalf("tries %+v", r.Tries)
			}
			noneRested(t, "commandcode-plan")

			// and for an agent speaking Anthropic's Messages, whose error
			// shape keeps no code
			reset()
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages",
				strings.NewReader(`{"model":"auto/fake-1","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`)))
			if rec.Code != x.status || !strings.Contains(rec.Body.String(), "no zero-data-retention upstream") || n() != 1 || b.n != 0 {
				t.Fatalf("messages: %d %s (commandcode %d, b %d)", rec.Code, rec.Body, n(), b.n)
			}
			rec = httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages",
				strings.NewReader(`{"model":"commandcode-plan/fake-1","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`)))
			if rec.Code != x.status || !strings.Contains(rec.Body.String(), "no zero-data-retention upstream") || n() != 2 {
				t.Fatalf("messages alone: %d %s (commandcode %d)", rec.Code, rec.Body, n())
			}
			noneRested(t, "commandcode-plan")

			// the switch off: Command Code is asked first again, and answers
			mu.Lock()
			zdr = false
			mu.Unlock()
			reset()
			code, body = postAs(t, s, "", `{"model":"auto/fake-1","messages":[{"role":"user","content":"hi"}]}`)
			if code != 200 || !strings.Contains(body, "from commandcode") || n() != 1 || b.n != 0 {
				t.Fatalf("switch off: %d %s (commandcode %d, b %d)", code, body, n(), b.n)
			}
		})
	}
}

// Only Command Code's own error code makes a refusal a setting's: another
// vendor's model refusal in the same words, or one in the same OpenAI
// error shape, still rests the model as before.
func TestZDRRefusalIsCommandCodesCodeOnly(t *testing.T) {
	for _, x := range []struct {
		status    int
		body      string
		zdr, rest bool // zdrRefused, modelRefused
	}{
		{422, zdrProvider422, true, false},
		{400, zdrGo400, true, false},
		{400, `Command Code: ` + zdrGo400, true, false},
		// the same words with no such code are another vendor's
		{422, `{"error":{"message":"This model has no zero-data-retention upstream. Remove the x-cmd-zdr header or choose a different model.","type":"invalid_request_error"}}`, false, true},
		{404, `{"error":{"message":"The model 'gpt-9' does not exist","type":"invalid_request_error","code":"model_not_found"}}`, false, true},
		{400, `{"error":{"message":"model \"gpt-6-sol\" is not accessible via the /chat/completions endpoint","code":"unsupported_api_for_model"}}`, false, true},
		// the code named in a message, not as the error's type or code
		{400, `{"error":{"message":"unknown model; see cmd_zdr_no_providers","type":"invalid_request_error"}}`, false, true},
		// not a refusal
		{200, zdrProvider422, false, false},
	} {
		if got := zdrRefused(x.status, []byte(x.body)); got != x.zdr {
			t.Errorf("zdrRefused(%d, %s) = %v", x.status, x.body, got)
		}
		if got := modelRefused(x.status, []byte(x.body)); got != x.rest {
			t.Errorf("modelRefused(%d, %s) = %v", x.status, x.body, got)
		}
	}
}
