package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// copilotRefusal is GitHub's answer to AlanOpsLab's Copilot account
// (plugins#2123), logged "Copilot: 402 Payment Required: payment
// required": a 402 and these words alone.
const copilotRefusal = "payment required"

// copilotQuotaFake signs a Copilot account in to a fake Copilot API that
// answers each turn, over HTTP and on its WebSocket's handshake, 402 with
// copilotRefusal and header (nil: none); it counts what was asked.
func copilotQuotaFake(t *testing.T, header http.Header) (posts, handshakes *atomic.Int32, host func() string) {
	t.Helper()
	socketOn(t)
	provider.ForgetCopilotForTest()
	t.Cleanup(provider.ForgetCopilotForTest)
	posts, handshakes = &atomic.Int32{}, &atomic.Int32{}
	var at atomic.Value
	at.Store("")
	copilotFake(t, "gho_copilot_free_2123", func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		at.Store(r.Host)
		switch r.URL.Path {
		case "/models":
			io.WriteString(w, copilotWSModels)
			return
		case "/responses", "/chat/completions":
		default:
			http.NotFound(w, r)
			return
		}
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			handshakes.Add(1)
		} else {
			posts.Add(1)
		}
		for k, vs := range header {
			w.Header()[k] = vs
		}
		w.WriteHeader(http.StatusPaymentRequired)
		io.WriteString(w, copilotRefusal)
	})
	return posts, handshakes, func() string { return at.Load().(string) }
}

func TestCopilot402DoesNotResendOrHold(t *testing.T) {
	for _, tc := range []struct {
		name, path, body string
		socket           bool
	}{
		{"codex", "/v1/responses", `{"model":"copilot/gpt-5.5","stream":true,"instructions":"be brief","input":[` + userPing + `]}`, true},
		{"chat", "/v1/chat/completions", `{"model":"copilot/gpt-5.3-codex","messages":[{"role":"user","content":"hi"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			posts, handshakes, _ := copilotQuotaFake(t, nil)
			s := New()
			for i := range 3 {
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
				if rec.Code != http.StatusPaymentRequired || !strings.Contains(rec.Body.String(), copilotRefusal) {
					t.Fatalf("request %d answered %d %s", i, rec.Code, rec.Body)
				}
			}
			if got := posts.Load() + handshakes.Load(); got != 3 || tc.socket && posts.Load() != 0 || !tc.socket && handshakes.Load() != 0 {
				t.Fatalf("three requests: HTTP %d, handshakes %d", posts.Load(), handshakes.Load())
			}
			restsNobody(t, "copilot")
			if len(s.Recent()) != 3 {
				t.Fatalf("got %d calls", len(s.Recent()))
			}
			for _, c := range s.Recent() {
				if c.Status != 402 || strings.Count(c.Error, "Copilot:") != 1 || !strings.Contains(c.Error, copilotRefusal) || strings.Contains(c.Error, "not asked again before") {
					t.Errorf("record %d %q", c.Status, c.Error)
				}
			}
		})
	}
}

func TestCopilot402HandshakeReturns402(t *testing.T) {
	posts, handshakes, _ := copilotQuotaFake(t, nil)
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses",
		strings.NewReader(`{"model":"copilot/gpt-5.5","stream":true,"instructions":"be brief","input":[`+userPing+`]}`)))
	if handshakes.Load() != 1 {
		t.Fatalf("%d handshakes", handshakes.Load())
	}
	if posts.Load() != 0 || rec.Code != 402 {
		t.Fatalf("status %d after %d posts", rec.Code, posts.Load())
	}
}

func TestCopilot402RetryAfterNamesTheTime(t *testing.T) {
	posts, handshakes, _ := copilotQuotaFake(t, http.Header{"Retry-After": {"1800"}})
	s := New()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"copilot/gpt-5.3-codex","messages":[{"role":"user","content":"hi"}]}`)))
	checkReply(t, rec.Code, rec.Body.String(), 402, copilotRefusal)
	if rec.Header().Get("Retry-After") != "1800" || posts.Load() != 1 || handshakes.Load() != 0 {
		t.Errorf("headers %v HTTP %d handshakes %d", rec.Header(), posts.Load(), handshakes.Load())
	}
	restsNobody(t, "copilot")
}

func TestCopilot402GroupReturnsPaymentRequired(t *testing.T) {
	posts, handshakes, _ := copilotQuotaFake(t, nil)
	p, err := provider.Find("copilot")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	var next atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"c1","model":"gpt-5.3-codex","choices":[{"index":0,"message":{"role":"assistant","content":"from the next"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	t.Cleanup(other.Close)
	if err := provider.Save(provider.Provider{ID: "next", Name: "Next", Key: "k", Chat: other.URL + "/v1", Models: []string{"gpt-5.3-codex"}}); err != nil {
		t.Fatal(err)
	}
	orderedTestGroup(t, "gpt-5.3-codex", "copilot/gpt-5.3-codex", "next/gpt-5.3-codex")
	s := New()
	for i := range 3 {
		code, body := postAs(t, s, "", `{"model":"auto/gpt-5.3-codex","messages":[{"role":"user","content":"hi"}]}`)
		if code != http.StatusPaymentRequired || !strings.Contains(body, copilotRefusal) {
			t.Fatalf("request %d answered %d %s", i, code, body)
		}
	}
	if posts.Load() != 3 || handshakes.Load() != 0 || next.Load() != 0 {
		t.Fatalf("Copilot posts %d handshakes %d next %d", posts.Load(), handshakes.Load(), next.Load())
	}
}
