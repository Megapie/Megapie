package gateway

import (
	"cmp"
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

// legal451Bodies are what a 451 came with: nothing (the reporter's
// vendor not known, so no body is made up for it), a line of text, an
// error object with no code magpie reads, and StepFun's
// censorship_blocked (#5089), which was read before.
var legal451Bodies = []struct{ name, ctype, body string }{
	{"bare", "text/plain", ""},
	{"text", "text/plain", "Unavailable For Legal Reasons"},
	{"json", "application/json", `{"error":{"message":"The request was blocked.","type":"invalid_request_error"}}`},
	{"stepfun", "application/json", `{"error":{"type":"censorship_blocked","message":"The content you provided or machine outputted is blocked."}}`},
}

// legalOK is a member that answers every request, as a stream when asked
// for one.
type legalOK struct {
	mu sync.Mutex
	n  int
}

func (a *legalOK) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	a.n++
	a.mu.Unlock()
	if strings.Contains(string(b), `"stream":true`) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, chatStreamOK)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, chatOK)
}

func (a *legalOK) asked() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.n
}

// legalOKOn saves provider id, served by up over Chat.
func legalOKOn(t *testing.T, id, model string, up http.Handler) {
	t.Helper()
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k", Models: []string{model}, Chat: srv.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
}

func TestLegal451ReturnsTheRefusalAndRestsNobody(t *testing.T) {
	asks := []struct {
		name, path string
		proto      provider.Protocol
		body       string
	}{
		{"chat", "/v1/chat/completions", provider.Chat, `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`},
		{"chat-stream", "/v1/chat/completions", provider.Chat, `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{"messages", "/v1/messages", provider.Anthropic, `{"model":"auto/m","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`},
		{"messages-stream", "/v1/messages", provider.Anthropic, `{"model":"auto/m","max_tokens":16,"stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{"responses", "/v1/responses", provider.Responses, `{"model":"auto/m","input":"hi"}`},
		{"responses-stream", "/v1/responses", provider.Responses, `{"model":"auto/m","stream":true,"input":"hi"}`},
	}
	for _, routing := range []string{provider.Ordered, ""} {
		for _, ask := range asks {
			for _, said := range legal451Bodies {
				name := cmp.Or(routing, "quota first") + "/" + ask.name + "/" + said.name
				t.Run(name, func(t *testing.T) {
					fresh(t)
					a := &scripted{replies: []reply{{http.StatusUnavailableForLegalReasons, said.ctype, said.body}}}
					scriptedOn(t, "a", ask.proto, a)
					b := &legalOK{}
					legalOKOn(t, "b", "m", b)
					on := true
					if err := provider.ConfigureGroup(provider.AutoGroupID("m"), []string{"a/m", "b/m"}, &routing, &on); err != nil {
						t.Fatal(err)
					}
					s := New()
					code, body := sendTo(s, ask.path, ask.body)
					if code != 451 || body != said.body || b.asked() != 0 || a.n != 1 {
						t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.asked())
					}
					r := lastRoute(s)
					if len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Rest != nil || r.Status != 451 {
						t.Fatalf("route %d, tries %+v", r.Status, r.Tries)
					}
					if s.resting("a") {
						t.Fatal("a 451 set the member aside")
					}
				})
			}
		}
	}
}

// A 451 named in a stream's error event, the reply's 200 already sent
// by the vendor but nothing of it said, is the same refusal.
func TestLegal451StreamEventReachesClient(t *testing.T) {
	fresh(t)
	const event = `data: {"error":{"code":451,"message":"The request was blocked."}}` + "\n\n"
	a := &scripted{replies: []reply{{200, "text/event-stream", event}}}
	scriptedOn(t, "a", provider.Chat, a)
	b := &legalOK{}
	legalOKOn(t, "b", "m", b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	s := New()
	code, body := sendTo(s, "/v1/chat/completions", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if code != http.StatusOK || !strings.Contains(body, "The request was blocked.") || strings.Contains(body, "from b") || a.n != 1 || b.asked() != 0 {
		t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.asked())
	}
	r := lastRoute(s)
	if len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Rest != nil {
		t.Fatalf("tries %+v", r.Tries)
	}
	if s.resting("a") {
		t.Fatal("a 451 set the member aside")
	}
}

func TestLegal451StopsAtTheFirstMember(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{http.StatusUnavailableForLegalReasons, "application/json", `{"error":{"message":"The request was blocked."}}`}}}
	scriptedOn(t, "a", provider.Chat, a)
	b := &scripted{replies: []reply{{http.StatusUnavailableForLegalReasons, "", ""}}}
	scriptedOn(t, "b", provider.Chat, b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	s := New()
	code, body := sendTo(s, "/v1/chat/completions", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 451 || body != a.replies[0].body || a.n != 1 || b.n != 0 {
		t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.n)
	}
	if s.resting("a") || s.resting("b") {
		t.Fatal("a 451 set a member aside")
	}
}

func TestLegal451OfARegionReachesClient(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{http.StatusUnavailableForLegalReasons, "application/json", `{"error":{"code":"unsupported_country_region_territory","message":"Country, region, or territory not supported"}}`}}}
	scriptedOn(t, "a", provider.Chat, a)
	b := &legalOK{}
	legalOKOn(t, "b", "m", b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	s := New()
	code, body := sendTo(s, "/v1/chat/completions", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 451 || body != a.replies[0].body || a.n != 1 || b.asked() != 0 {
		t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.asked())
	}
	if s.resting("a") {
		t.Fatal("a region's 451 set the member aside")
	}
}

// What reads a 451 apart from a held try: System One's group loop
// (decideFailed and retryable) and a stream's late error frame
// (restAfter). Each fails over, and none rests.
func TestLegal451ReadEverywhere(t *testing.T) {
	for _, said := range legal451Bodies {
		checkErrorOutput(t, http.StatusUnavailableForLegalReasons, []byte(said.body))
		assertGroupError(t, 451, said.body, false)
	}
}

func TestLegal451PluginMemberReachesClient(t *testing.T) {
	t.Setenv("FAKE_ZCODE", "1")
	var mu sync.Mutex
	asked := 0
	movedFake(t, "zcode", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		mu.Lock()
		asked++
		mu.Unlock()
		w.WriteHeader(http.StatusUnavailableForLegalReasons)
	}))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	b := &legalOK{}
	legalOKOn(t, "b", "GLM-5.3", b)
	orderedTestGroup(t, "GLM-5.3", "zcode/GLM-5.3", "b/GLM-5.3")
	s := New()
	code, body := sendTo(s, "/v1/chat/completions", `{"model":"auto/GLM-5.3","messages":[{"role":"user","content":"hi"}]}`)
	mu.Lock()
	n := asked
	mu.Unlock()
	if code != 451 || n != 1 || b.asked() != 0 {
		t.Fatalf("%d %s (zcode %d, b %d)", code, body, n, b.asked())
	}
	r := lastRoute(s)
	if len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Rest != nil {
		t.Fatalf("tries %+v", r.Tries)
	}
}
