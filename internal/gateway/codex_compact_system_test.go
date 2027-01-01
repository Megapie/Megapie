package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// chatgptSystem400 is what the ChatGPT backend answers a request carrying
// the system role with, passed through the relay above it unchanged
// (jian-cui's sub2api error log, #5067).
const chatgptSystem400 = `{"detail":"System messages are not allowed"}`

// sub2apiSystem400 is the same refusal as a current sub2api words it to
// its client (writeOpenAIUpstreamClientError: the upstream's detail as the
// message, the type invalid_request_error), and sub2apiOld400 as the
// reporter's sub2api did, every refusal "Upstream request failed"
// (app.log: "answered 400 (sub2api: Upstream request failed)").
const (
	sub2apiSystem400 = `{"error":{"type":"invalid_request_error","message":"System messages are not allowed"}}`
	sub2apiOld400    = `{"error":{"type":"upstream_error","message":"Upstream request failed"}}`
)

// systemCompaction is a Codex compaction whose history begins with Codex's
// developer message, as every one of Codex's does.
const systemCompaction = `{"model":"fake/m1","stream":true,"store":false,"prompt_cache_key":"thread-5067",
  "input":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"You are Codex, a coding agent."}]},
  {"type":"message","role":"user","content":[{"type":"input_text","text":"fix the login bug"}]},
  {"type":"message","role":"assistant","content":[{"type":"output_text","text":"I fixed main.go"}]},
  {"type":"compaction_trigger"}]}`

var summaryReply = sse(
	`data: {"type":"response.created","response":{"id":"resp_v1","status":"in_progress","output":[]}}`,
	`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"SUMMARY"}]}}`,
	`data: {"type":"response.completed","response":{"id":"resp_v1","status":"completed","output":[]}}`)

// codexRelay puts the fake provider on a relay of a ChatGPT account: a
// body carrying the system role is answered with refusal, anything else
// is summarised. It records each body it was sent.
func codexRelay(t *testing.T, refusal func(w http.ResponseWriter)) *[]string {
	t.Helper()
	setup(t, provider.Responses, &fake{t: t})
	var mu sync.Mutex
	got := &[]string{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		*got = append(*got, string(b))
		mu.Unlock()
		if strings.Contains(string(b), `"role":"system"`) {
			refusal(w)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, summaryReply)
	}))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "fake", Name: "Fake", Key: "k", Models: []string{"m1"}, Responses: up.URL + "/v1"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return got
}

func refuseWith(status int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

func errorEvent(typ, msg string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\""+typ+"\",\"message\":\""+msg+"\"}}\n\n")
	}
}

func TestCodexCompactSystemRefusedDoesNotRewriteRole(t *testing.T) {
	for name, refusal := range map[string]func(http.ResponseWriter){
		"passed through":              refuseWith(400, chatgptSystem400),
		"sub2api":                     refuseWith(400, sub2apiSystem400),
		"older sub2api":               refuseWith(400, sub2apiOld400),
		"in the stream":               errorEvent("invalid_request_error", "System messages are not allowed"),
		"older sub2api in the stream": errorEvent("upstream_error", "Upstream request failed"),
	} {
		t.Run(name, func(t *testing.T) {
			got := codexRelay(t, refusal)
			code, body := codexPost(t, systemCompaction)
			want := 400
			if strings.Contains(name, "stream") {
				want = 502
			}
			msg := "System messages are not allowed"
			if strings.HasPrefix(name, "older sub2api") {
				msg = "Upstream request failed"
			}
			if code != want || !strings.Contains(body, msg) || len(*got) != 1 || !strings.Contains((*got)[0], `"role":"system"`) {
				t.Errorf("%d %s, requests %q", code, body, *got)
			}
		})
	}
}

func TestCodexCompactSystemRefusalLeavesNextClientRequestAlone(t *testing.T) {
	for name, refusal := range map[string]func(http.ResponseWriter){
		"status":    refuseWith(400, sub2apiSystem400),
		"in stream": errorEvent("upstream_error", "Upstream request failed"),
	} {
		t.Run(name, func(t *testing.T) {
			setup(t, provider.Responses, &fake{t: t})
			var mu sync.Mutex
			calls := 0
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				mu.Lock()
				calls++
				mu.Unlock()
				refusal(w)
			}))
			t.Cleanup(up.Close)
			if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Models: []string{"m1"}, Responses: up.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
			s := New()
			for i := range 4 {
				mu.Lock()
				calls = 0
				mu.Unlock()
				rec := codexPostTo(s, systemCompaction)
				want := 400
				if name == "in stream" {
					want = 502
				}
				if rec.Code != want || (want == 400 && rec.Body.String() != sub2apiSystem400) || (want == 502 && !strings.Contains(rec.Body.String(), "Upstream request failed")) {
					t.Fatalf("compaction %d: %d %s", i+1, rec.Code, rec.Body)
				}
				mu.Lock()
				n := calls
				mu.Unlock()
				if n != 1 {
					t.Errorf("compaction %d: asks %d", i+1, n)
				}
			}
		})
	}
}
