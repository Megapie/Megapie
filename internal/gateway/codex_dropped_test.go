package gateway

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// edgeDropped is what ylorn's ChatGPT backend answered to a request whose
// screenshot took it past about 1 MiB (Discord, v0.1.1179), and
// ScarfQian's to a 1.1 MiB computer-use turn (#1628): Envoy's own 503
// behind Cloudflare, as text, before any reply.
const edgeDropped = "upstream connect error or disconnect/reset before headers. reset reason: remote connection failure"

// dropsBig stands in for that ChatGPT backend: a body past 1 MiB is
// answered with edgeDropped the first *drops times (every time while it
// is below zero) and served after; a smaller one is served. It notes the
// account asked each time.
func dropsBig(t *testing.T, tried *[]string, drops *int) {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*tried = append(*tried, r.Header.Get("chatgpt-account-id"))
		if len(b) > 1<<20 && *drops != 0 {
			if *drops > 0 {
				*drops--
			}
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Server", "cloudflare")
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, edgeDropped)
			return
		}
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
			`data: {"type":"response.output_text.delta","delta":"pong"}`,
			`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`))
	}))
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
}

// screenshotTurn is a Responses turn with a PNG screenshot of about n
// bytes inline, base64 as an agent sends it. Its bytes aren't an image
// any decoder reads, so nothing on the way makes it smaller.
func screenshotTurn(t *testing.T, n int) string {
	t.Helper()
	raw := make([]byte, n*3/4)
	rand.Read(raw)
	b, _ := json.Marshal(map[string]any{"model": "gpt-5.5", "stream": true, "input": []any{
		map[string]any{"type": "message", "role": "user", "content": []any{
			map[string]any{"type": "input_text", "text": "what does this screenshot show?"},
			map[string]any{"type": "input_image", "image_url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)},
		}}}})
	return string(b)
}

func TestCodexLargeRequestsDoNotReplay(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status, size int
		message      string
	}{
		{"reset", 503, 1200 << 10, edgeDropped},
		{"unbuffered", 507, 600 << 10, edgeUnbufferedSaid},
	} {
		for _, route := range []struct {
			name   string
			spares []string
			drops  int
		}{
			{"transient", []string{"spare@example.com"}, 2},
			{"persistent", []string{"spare@example.com"}, -1},
			{"relayed", nil, 1},
		} {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				codexSignedIn(t, route.spares...)
				var tried []string
				drops := route.drops
				if tc.status == 503 {
					dropsBig(t, &tried, &drops)
				} else {
					unbuffers(t, &tried, &drops, tc.message)
				}
				input := screenshotTurn(t, tc.size)
				for i := range 2 {
					if i == 1 {
						drops = -1
					}
					code, body := codexPost(t, input)
					if code != tc.status || body != tc.message || len(tried) != i+1 || tried[i] != "acct-1" {
						t.Fatalf("turn %d: %d %s tried %v", i, code, body, tried)
					}
					if r := restingNow(t); len(r) != 0 {
						t.Fatalf("unexpected rest: %v", r)
					}
				}
				drops = 0
				code, body := codexPost(t, input)
				if code != 200 || !strings.Contains(body, "pong") || strings.Join(tried, ",") != "acct-1,acct-1,acct-1" {
					t.Fatalf("new request: %d %s tried %v", code, body, tried)
				}
			})
		}
	}
}

// The same 503 to a small request is the backend's trouble, as it is in
// an outage: it is relayed as the 503 it is, for the client to try again.
func TestCodexEdgeResetSmallBodyStays503(t *testing.T) {
	codexSignedIn(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, edgeDropped)
	}))
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })

	code, body := codexPost(t, `{"model":"gpt-5.5","stream":true,"input":"ping"}`)
	if code != http.StatusServiceUnavailable || !strings.Contains(body, "reset reason") {
		t.Fatalf("status %d: %s", code, body)
	}
}

// edgeUnbufferedSaid is the body of the 507 sparrowu93's ChatGPT backend
// answered through magpie in pi (#2034), which pi was told as "Codex: 507
// Insufficient Storage: exceeded request buffer limit while retrying
// upstream": Envoy's own, when its first try at the backend failed and
// the request was more than it buffers to try again.
const edgeUnbufferedSaid = "exceeded request buffer limit while retrying upstream"

// unbuffers stands in for that backend: every request is answered the 507
// the first *drops times (every time while it is below zero) and served
// after. It notes the account asked each time.
func unbuffers(t *testing.T, tried *[]string, drops *int, said string) {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		*tried = append(*tried, r.Header.Get("chatgpt-account-id"))
		if *drops != 0 {
			if *drops > 0 {
				*drops--
			}
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusInsufficientStorage)
			io.WriteString(w, said)
			return
		}
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
			`data: {"type":"response.output_text.delta","delta":"pong"}`,
			`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`))
	}))
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
}

// A 507 that doesn't say Envoy's words is the vendor's own, and is
// relayed as it came.
func TestCodexOther507Stays(t *testing.T) {
	codexSignedIn(t)
	var tried []string
	drops := -1
	unbuffers(t, &tried, &drops, "disk full")

	code, body := codexPost(t, `{"model":"gpt-5.5","stream":true,"input":"ping"}`)
	if code != http.StatusInsufficientStorage || !strings.Contains(body, "disk full") || strings.Contains(body, "compact") {
		t.Fatalf("status %d: %s", code, body)
	}
}
