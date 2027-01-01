package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// What the ChatGPT backend and what is before it say of a turn they fail.
const (
	backend500  = `{"error":{"message":"The server had an error while processing your request.","type":"server_error"}}`
	backendRate = `{"error":{"type":"rate_limit_exceeded","code":"rate_limit_exceeded","message":"Rate limit reached for gpt-5.5. Please try again in 20ms."}}`
	backendOut  = `{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached","plan_type":"plus","resets_in_seconds":7200}}`
)

// cutStream is a turn's first frames, its connection then closed.
var cutStream = reply{200, "cut", sse(overloadedLead...)}

// dropped is a connection closed with nothing of a reply.
var dropped = reply{ctype: "cut"}

// acctBackend is a ChatGPT backend that answers an account's n-th request
// (from 0) as says does, and keeps who was asked.
type acctBackend struct {
	says func(acct string, n int) reply
	mu   sync.Mutex
	asks []string
}

func (b *acctBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.ReadAll(r.Body)
	if !strings.HasSuffix(r.URL.Path, "/responses") {
		http.NotFound(w, r)
		return
	}
	acct := strings.TrimPrefix(r.Header.Get("chatgpt-account-id"), "acct-")
	b.mu.Lock()
	n := 0
	for _, a := range b.asks {
		if a == acct {
			n++
		}
	}
	b.asks = append(b.asks, acct)
	x := b.says(acct, n)
	b.mu.Unlock()
	if x.ctype == "cut" {
		if x.code != 0 {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, x.body)
			w.(http.Flusher).Flush()
		}
		if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
			c.Close()
		}
		return
	}
	if x.ctype != "" {
		w.Header().Set("Content-Type", x.ctype)
	} else {
		w.Header()["Content-Type"] = nil
	}
	w.WriteHeader(x.code)
	io.WriteString(w, x.body)
}

// got is the accounts asked since the last look, in order.
func (b *acctBackend) got() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := strings.Join(b.asks, " ")
	b.asks = nil
	return s
}

// acctsSaying signs Codex in to ChatGPT with acct-1, and magpie to the
// spares, asked after it in order, on a backend that answers as says does.
func acctsSaying(t *testing.T, says func(acct string, n int) reply, spares ...string) *acctBackend {
	t.Helper()
	codexSignedIn(t, spares...)
	if len(spares) > 0 {
		if err := provider.SetRouting("codex", provider.Ordered); err != nil {
			t.Fatal(err)
		}
	}
	b := &acctBackend{says: says}
	up := httptest.NewServer(b)
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	return b
}

// turnAs asks s for a turn of model as Codex sends one, or, codex false,
// with Codex's name and ids but without the headers its binary puts on
// every turn: an app that goes by its name.
func turnAs(s *Server, codex bool, model string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(codexKindBody(model, "th-parent", "th-parent")))
	req.Header = codexKindHeaders("", "th-parent")
	if !codex {
		req.Header.Del("x-codex-window-id")
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestCodexTurnDoesNotRepeatBackendFailures(t *testing.T) {
	for _, f := range []struct {
		name     string
		says     reply
		status   int
		contains string
	}{
		{"500", reply{500, "application/json", backend500}, 500, "server_error"},
		{"503", reply{503, "text/plain", "upstream connect error"}, 503, "upstream connect error"},
		{"rate", reply{429, "application/json", backendRate}, 429, "rate_limit_exceeded"},
		{"dropped", dropped, 502, "error"},
		{"cut", cutStream, 200, "response.failed"},
	} {
		for i, spares := range [][]string{nil, {"b@example.com"}, {"b@example.com", "c@example.com"}} {
			t.Run(f.name+" on "+strconv.Itoa(i+1), func(t *testing.T) {
				b := acctsSaying(t, func(acct string, n int) reply {
					if acct != "1" || n != 0 {
						return reply{200, "", codexAnswer}
					}
					return f.says
				}, spares...)
				s := New()
				for _, codex := range []bool{true, false} {
					rec := turnAs(s, codex, "gpt-5.5")
					if got := b.got(); got != "1" || rec.Code != f.status || !strings.Contains(rec.Body.String(), f.contains) || strings.Contains(rec.Body.String(), "event: response.completed\n") {
						t.Errorf("Codex=%v: asked %q, got %d %.390s", codex, got, rec.Code, rec.Body)
					}
					if f.name == "cut" {
						var created, failed int
						for _, ev := range events(rec.Body.String()) {
							switch ev["type"] {
							case "response.created":
								created++
							case "response.failed":
								failed++
							case "response.completed":
								t.Fatal("stream was cut, reported completion")
							}
						}
						if created != 1 || failed != 1 {
							t.Errorf("created %d, failed %d: %.500s", created, failed, rec.Body)
						}
					}
				}
			})
		}
	}
}

func TestCodexServerErrorStopsWithAccountsAndGroupMembersLeft(t *testing.T) {
	for _, n := range []int{0, 1} {
		for _, group := range []bool{false, true} {
			t.Run(strconv.Itoa(n)+" spares, group "+strconv.FormatBool(group), func(t *testing.T) {
				b := acctsSaying(t, func(string, int) reply { return reply{500, "application/json", backend500} }, []string{"b@example.com"}[:n]...)
				model := "gpt-5.5"
				if group {
					fallbackServed(t, model)
					typeCodexModels(t, model)
					orderedTestGroup(t, model, "codex/gpt-5.5", "fb/gpt-5.5")
					model = "auto/" + model
				} else {
					fallbackSaved(t)
				}
				for _, codex := range []bool{true, false} {
					rec := turnAs(New(), codex, model)
					if got := b.got(); got != "1" || rec.Code != 500 || rec.Body.String() != backend500 {
						t.Errorf("Codex=%v: asked %q, got %d %s", codex, got, rec.Code, rec.Body)
					}
				}
			})
		}
	}
}

// fallbackServed adds the provider fb, whose model answers.
func fallbackServed(t *testing.T, model string) {
	t.Helper()
	up := httptest.NewServer(&scripted{replies: []reply{{200, "text/event-stream", sse(
		`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"from the fallback"}`,
		`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"f1","status":"completed","output":[]}}`)}}})
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "fb", Name: "FB", Key: "k", Models: []string{model}, Responses: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
}

// fallbackSaved is fallbackServed, m the Codex subscription's fallback.
func fallbackSaved(t *testing.T) {
	t.Helper()
	fallbackServed(t, "m")
	if err := provider.Save(provider.Provider{ID: "codex", Fallback: []string{"fb/m"}}); err != nil {
		t.Fatal(err)
	}
}

func TestCodexDirectShowsTheSelectedAccountsError(t *testing.T) {
	for _, spent := range []string{"1", "2"} {
		t.Run("account "+spent+" out", func(t *testing.T) {
			b := acctsSaying(t, func(acct string, _ int) reply {
				if acct == spent {
					return reply{429, "application/json", backendOut}
				}
				return reply{500, "application/json", backend500}
			}, "b@example.com")
			s := New()
			want := backend500
			status := 500
			if spent == "1" {
				want = backendOut
				status = 429
			}
			for i := range 3 {
				rec := turnAs(s, true, "gpt-5.5")
				if got := b.got(); got != "1" || rec.Code != status || rec.Body.String() != want {
					t.Errorf("request %d asked %q: %d %s", i, got, rec.Code, rec.Body)
				}
			}
		})
	}
}

func TestCodexIgnoresOldRetrySettings(t *testing.T) {
	one, spare := 1, []string{"b@example.com"}
	for _, c := range []struct {
		name   string
		count  int // Settings', -1 unset
		codes  string
		p      provider.Provider
		spares []string
	}{
		{"one retry", 1, "", provider.Provider{}, nil},
		{"500 asked again", -1, "500", provider.Provider{}, nil},
		{"one retry, two accounts", -1, "", provider.Provider{RetryCount: &one}, spare},
		{"500 asked again, two accounts", -1, "", provider.Provider{RetryCodes: "500"}, spare},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := acctsSaying(t, func(string, int) reply { return reply{500, "application/json", backend500} }, c.spares...)
			retryRulesSet(t, c.count, c.codes, "")
			c.p.ID = "codex"
			if err := provider.Save(c.p); err != nil {
				t.Fatal(err)
			}
			rec := turnAs(New(), true, "gpt-5.5")
			if got := b.got(); got != "1" || rec.Code != 500 || rec.Body.String() != backend500 {
				t.Errorf("asked %q: %d %s", got, rec.Code, rec.Body)
			}
		})
	}
}

func TestCodexOverloadReturnsOncePerRequest(t *testing.T) {
	status := reply{529, "application/json", overloadedStatus}
	stream := reply{200, "", sse(append(slices.Clone(overloadedLead), overloadedFailed)...)}
	for _, c := range []struct {
		name  string
		says  reply
		codex bool
	}{
		{"Codex", status, true},
		{"Codex, on the stream", stream, true},
		{"another agent", status, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var over atomic.Bool
			over.Store(true)
			b := acctsSaying(t, func(string, int) reply {
				if over.Load() {
					return c.says
				}
				return reply{200, "", codexAnswer}
			})
			s := New()
			for i := range 3 {
				rec := turnAs(s, c.codex, "gpt-5.5")
				if got := b.got(); got != "1" || rec.Code != c.says.code || !strings.Contains(rec.Body.String(), "server_is_overloaded") {
					t.Fatalf("request %d asked %q: %d %.400s", i+1, got, rec.Code, rec.Body)
				}
			}
			over.Store(false)
			if rec := turnAs(s, c.codex, "gpt-5.5"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "hello") {
				t.Fatalf("answered: %d %s", rec.Code, rec.Body)
			}
			if got := b.got(); got != "1" {
				t.Fatalf("success asked %q", got)
			}
			over.Store(true)
			turnAs(s, c.codex, "gpt-5.5")
			if got := b.got(); got != "1" {
				t.Errorf("a new overload after an answer: asked %q", got)
			}
		})
	}
}

func TestCodexWaitHeaderDoesNotRepeatTheRequest(t *testing.T) {
	b := acctsSaying(t, func(_ string, n int) reply {
		if n == 0 {
			return reply{500, "application/json", backend500}
		}
		return reply{200, "", codexAnswer}
	})
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(codexKindBody("gpt-5.5", "th-parent", "th-parent")))
	req.Header = codexKindHeaders("", "th-parent")
	req.Header.Set(provider.WaitHeader, "60")
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, req)
	if got := b.got(); got != "1" || rec.Code != 500 || rec.Body.String() != backend500 {
		t.Errorf("asked %q; told %d %s", got, rec.Code, rec.Body)
	}
}
