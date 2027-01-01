package gateway

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestDirectFailureIgnoresLegacyRetryPreference(t *testing.T) {
	limited := reply{429, "", `{"error":{"message":"Rate limit exceeded, please try again later"}}`}
	busy := reply{503, "", `{"error":{"message":"upstream connect error"}}`}
	for _, x := range []struct {
		name  string
		first reply
	}{{"429", limited}, {"busy", busy}} {
		for _, off := range []bool{false, true} {
			fresh(t)
			a := &scripted{replies: []reply{x.first, x.first, {200, "", chatOK}}}
			if off {
				a.limited = http.Header{"X-Should-Retry": {"true"}}
			}
			up := httptest.NewServer(a)
			t.Cleanup(up.Close)
			if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Chat: up.URL + "/v1", RetryInPlaceOff: off}); err != nil {
				t.Fatal(err)
			}
			code, body := postAs(t, New(), "", `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`)
			if code != x.first.code || body != x.first.body || a.n != 1 {
				t.Errorf("%s, off=%t: %d after %d tries: %s", x.name, off, code, a.n, body)
			}
		}
	}

	// a connection the vendor drops before it answers
	for _, off := range []bool{false, true} {
		fresh(t)
		var n atomic.Int32
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			if n.Add(1) == 1 {
				c, _, _ := w.(http.Hijacker).Hijack()
				c.(*net.TCPConn).SetLinger(0)
				c.Close()
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(chatOK))
		}))
		t.Cleanup(up.Close)
		if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Chat: up.URL + "/v1", RetryInPlaceOff: off}); err != nil {
			t.Fatal(err)
		}
		code, body := postAs(t, New(), "", `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`)
		if code != 502 || n.Load() != 1 || !strings.Contains(body, "error") {
			t.Errorf("dropped, off=%t: %d after %d tries: %s", off, code, n.Load(), body)
		}
	}
}

func TestGroupDoesNotRotateOnTransientRateLimit(t *testing.T) {
	fresh(t)
	limited := reply{429, "", `{"error":{"message":"Rate limit exceeded, please try again later"}}`}
	a := &scripted{replies: []reply{limited}}
	b := &scripted{replies: []reply{limited, {200, "", chatOK}}}
	for id, s := range map[string]*scripted{"a": a, "b": b} {
		up := httptest.NewServer(s)
		t.Cleanup(up.Close)
		if err := provider.Save(provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k", Models: []string{"m"}, Chat: up.URL + "/v1", RetryInPlaceOff: id == "a"}); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "m", "a/m", "b/m")
	code, body := postAs(t, New(), "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 429 || body != limited.body || a.n != 1 || b.n != 0 {
		t.Fatalf("%d (a asked %d times, b %d): %s", code, a.n, b.n, body)
	}
}

func TestUpstreamNoRetry(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		hint   string
		want   int
	}{
		{"request timeout", 408, "false", 408},
		{"limited", 429, "false", 429},
		{"internal error", 500, "false", 500},
		{"bad gateway", 502, " FaLsE ", 502},
		{"busy", 503, "False", 503},
		{"gateway timeout", 504, "false", 504},
		{"cloudflare timeout", 524, "false", 524},
		{"overloaded", 529, "false", 529},
		{"true on bad request", 400, "true", 400},
		{"true", 429, "true", 429},
		{"unknown", 429, "no", 429},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			var calls atomic.Int32
			serveOn(t, "a", "k", []string{"m"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch calls.Add(1) {
				case 1:
					w.Header().Set("X-Should-Retry", tc.hint)
					w.WriteHeader(tc.status)
					io.WriteString(w, `{"error":{"message":"busy"}}`)
				case 2:
					w.WriteHeader(503)
					io.WriteString(w, `{"error":{"message":"busy"}}`)
				default:
					io.WriteString(w, chatOK)
				}
			}))
			s := New()
			const req = `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`
			if code, body := postAs(t, s, "", req); code != tc.want || calls.Load() != 1 || body != `{"error":{"message":"busy"}}` {
				t.Fatalf("got %d after %d calls, want %d: %s", code, calls.Load(), tc.want, body)
			}
			tries := s.trace.routes[len(s.trace.routes)-1].Tries
			if len(tries) != 1 || tries[0].Rest != nil {
				t.Fatalf("ordinary error changed account availability: %+v", tries)
			}
			if code, body := postAs(t, s, "", req); code != 503 || calls.Load() != 2 || body != `{"error":{"message":"busy"}}` {
				t.Fatalf("next request: %d after %d total calls: %s", code, calls.Load(), body)
			}
		})
	}
}

func TestUpstreamNoRetryInAGroup(t *testing.T) {
	fresh(t)
	a := &scripted{limited: http.Header{"X-Should-Retry": {"false"}}, replies: []reply{{429, "", `{"error":{"message":"Rate limit exceeded"}}`}}}
	b := &scripted{replies: []reply{{503, "", `{"error":{"message":"upstream connect error"}}`}, {200, "", chatOK}}}
	scriptedOn(t, "a", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	code, body := postAs(t, New(), "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 429 || body != a.replies[0].body || a.n != 1 || b.n != 0 {
		t.Fatalf("got %d (A %d, B %d), want A's 429: %s", code, a.n, b.n, body)
	}
}

// A configured retry budget cannot override a refusal to retry. A pass
// code also rules out handing the request to the next member (#10287).
func TestUpstreamNoRetryWithRules(t *testing.T) {
	for _, tc := range []struct {
		name, hint, pass string
		group            bool
		want, a, b       int
	}{
		{"listed", "false", "", false, 503, 1, 0},
		{"ordinary", "", "", false, 503, 1, 0},
		{"fallback", "false", "", true, 503, 1, 0},
		{"pass", "false", "503", true, 503, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			retryRulesSet(t, 2, "500-504", tc.pass)
			var calls atomic.Int32
			serveOn(t, "a", "k", []string{"m"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if tc.hint != "" {
					w.Header().Set("X-Should-Retry", tc.hint)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(503)
				io.WriteString(w, busy502)
			}))
			req := hiChat
			b := &scripted{replies: []reply{{200, "", chatOK}}}
			if tc.group {
				scriptedOn(t, "b", provider.Chat, b)
				orderedTestGroup(t, "m", "a/m", "b/m")
				req = `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`
			}
			code, body := postAs(t, New(), "", req)
			if a := int(calls.Load()); code != tc.want || body != busy502 || a != tc.a || b.n != tc.b {
				t.Fatalf("got %d (A %d, B %d), want %d (A %d, B %d): %s", code, a, b.n, tc.want, tc.a, tc.b, body)
			}
		})
	}
}
