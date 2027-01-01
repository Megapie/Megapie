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

// openCodeBareBody is what OpenCode's gateway answered s-leeq's turn-start
// requests (yetone/magpie#3740): a 400 whose body names the model and
// nothing else — no error in it, no reason, no request id.
const openCodeBareBody = `{"model":"deepseek-v4.1-flash"}`

// openCodeServed is a turn the gateway answers.
const openCodeServed = `{"id":"gw-1","object":"chat.completion","model":"deepseek-v4.1-flash","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}}`

// bareOpenCode answers the first refusals requests with the bare 400,
// then the rest with served; beyond that, replies[i], the last one after
// that. It counts what it was asked.
type bareOpenCode struct {
	mu       sync.Mutex
	refusals int
	replies  []bareReply
	asked    int
}

// bareReply is an answer of the gateway's, with the status it came as.
type bareReply struct {
	code int
	body string
}

func (b *bareOpenCode) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		io.Copy(io.Discard, r.Body)
		r.Body.Close()
	}
	b.mu.Lock()
	i := b.asked
	b.asked++
	b.mu.Unlock()
	var x bareReply
	switch {
	case i < b.refusals:
		x = bareReply{400, openCodeBareBody}
	case i-b.refusals < len(b.replies):
		x = b.replies[i-b.refusals]
	default:
		x = b.replies[len(b.replies)-1]
	}
	return &http.Response{StatusCode: x.code, Status: statusText(x.code),
		Header: http.Header{"Content-Type": {"application/json"}},
		Body:   io.NopCloser(strings.NewReader(x.body)), Request: r}, nil
}

func statusText(code int) string {
	if code == 200 {
		return "200 OK"
	}
	return "400 Bad Request"
}

func (b *bareOpenCode) went() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.asked
}

func openCodeGoOf(t *testing.T, b http.RoundTripper) *Server {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := provider.Save(provider.Provider{ID: "ocgo", Name: "OpenCode Go", Key: "k",
		Chat: "https://opencode.ai/zen/go/v1", Models: []string{"deepseek-v4.1-flash"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	s.client = &http.Client{Transport: b}
	return s
}

// postChat asks the gateway as s-leeq's client did, on /v1/chat/completions.
func postChat(t *testing.T, s *Server) (int, string) {
	t.Helper()
	req := httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"ocgo/deepseek-v4.1-flash","messages":[{"role":"user","content":"hello"}]}`))
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestOpenCodeGoBare400LeavesAnotherCallToClient(t *testing.T) {
	b := &bareOpenCode{refusals: 1, replies: []bareReply{{200, openCodeServed}}}
	s := openCodeGoOf(t, b)
	code, out := postChat(t, s)
	if code != 400 || out != openCodeBareBody || b.went() != 1 {
		t.Fatalf("%d %q, asked %d times", code, out, b.went())
	}
	code, out = postChat(t, s)
	if code != 200 || !strings.Contains(out, `"ok"`) || b.went() != 2 {
		t.Fatalf("%d %q, asked %d times", code, out, b.went())
	}
}

func TestOpenCodeGoBare400Preserved(t *testing.T) {
	b := &bareOpenCode{refusals: 99, replies: []bareReply{{200, openCodeServed}}}
	code, out := postChat(t, openCodeGoOf(t, b))
	if code != http.StatusBadRequest || out != openCodeBareBody {
		t.Fatalf("%d %q", code, out)
	}
	if b.went() != 1 {
		t.Fatalf("asked %d times", b.went())
	}
}

func TestOpenCodeGoBare400RestsNobody(t *testing.T) {
	b := &bareOpenCode{refusals: 1, replies: []bareReply{{200, openCodeServed}}}
	s := openCodeGoOf(t, b)
	other := 0
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if provider.OpenCodeURL(r.URL.String()) {
			return b.RoundTrip(r)
		}
		io.Copy(io.Discard, r.Body)
		other++
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(openCodeServed)), Request: r}, nil
	})}
	if err := provider.Save(provider.Provider{ID: "oth", Name: "Other", Key: "k",
		Chat: "https://other.example/v1", Models: []string{"deepseek-v4.1-flash"}}); err != nil {
		t.Fatal(err)
	}
	orderedTestGroup(t, "deepseek-v4.1-flash", "ocgo/deepseek-v4.1-flash", "oth/deepseek-v4.1-flash")
	ask := func(say string) (int, string) {
		req := httptest.NewRequest("POST", "/v1/chat/completions",
			strings.NewReader(`{"model":"auto/deepseek-v4.1-flash","messages":[{"role":"user","content":"`+say+`"}]}`))
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, body := ask("the big one"); code != 400 || body != openCodeBareBody || b.went() != 1 || other != 0 {
		t.Fatalf("first: %d %s, OpenCode asked %d, the other %d", code, body, b.went(), other)
	}
	if code, body := ask("a small one"); code != 200 || !strings.Contains(body, `"ok"`) || b.went() != 2 || other != 0 {
		t.Fatalf("second: %d %s, OpenCode asked %d, the other %d", code, body, b.went(), other)
	}
}

// A 400 that names anything — here the session OpenCode answers a request
// without — is an error, and goes to the caller as it came.
func TestOpenCodeGoError400Untouched(t *testing.T) {
	b := &bareOpenCode{replies: []bareReply{{400, openCodeMissing}}}
	code, out := postChat(t, openCodeGoOf(t, b))
	if code != http.StatusBadRequest || !strings.Contains(out, "x-opencode-session") {
		t.Fatalf("%d %q", code, out)
	}
	if b.went() != 1 {
		t.Fatalf("asked %d times", b.went())
	}
}
