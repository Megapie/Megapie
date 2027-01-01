package gateway

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// overloadedStatus is the ChatGPT backend's overload said as a status.
const overloadedStatus = `{"error":{"type":"server_error","code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}`

// codexAnswer is a turn the ChatGPT backend answers, its frames first.
var codexAnswer = sse(append(slices.Clone(overloadedLead),
	`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"hello"}`,
	`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"r1","status":"completed","output":[],"usage":{"input_tokens":9,"output_tokens":2}}}`)...)

// overloadedBackend stands in for the ChatGPT backend, answering the n-th
// request (from 0) with replies[n], the last one after that; it keeps
// every request's body and headers. A 200 goes with no Content-Type, as
// the backend sends it.
type overloadedBackend struct {
	replies []reply
	mu      sync.Mutex
	bodies  [][]byte
	heads   []http.Header
}

func (o *overloadedBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	o.mu.Lock()
	i := min(len(o.bodies), len(o.replies)-1)
	o.bodies = append(o.bodies, b)
	o.heads = append(o.heads, r.Header.Clone())
	o.mu.Unlock()
	x := o.replies[i]
	if x.ctype != "" {
		w.Header().Set("Content-Type", x.ctype)
	} else {
		w.Header()["Content-Type"] = nil
	}
	w.WriteHeader(x.code)
	io.WriteString(w, x.body)
}

func (o *overloadedBackend) asked() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.bodies)
}

// oneCodexAccount is Codex signed in to ChatGPT with its one account and
// nothing else on in magpie, the ChatGPT backend o: a turn on one of
// Codex's own models is relayed as it came (codexAccounts), nobody else
// to ask.
func oneCodexAccount(t *testing.T, o *overloadedBackend) {
	t.Helper()
	codexSignedIn(t)
	up := httptest.NewServer(o)
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	if id, routed := codexAccounts(httptest.NewRequest("POST", CodexPath+"/responses", nil), "gpt-5.5"); routed {
		t.Fatalf("one account goes through routing as %s", id)
	}
}

const oneAccountTurn = `{"model":"gpt-5.5","stream":true,"input":"ping"}`

// noneResting says no account rests after an overload: no account is at
// fault for it. Its model may (overloadHold).
func noneResting(t *testing.T) {
	t.Helper()
	restingUntil.Lock()
	defer restingUntil.Unlock()
	if len(restingUntil.m) > 0 {
		t.Fatalf("rested for an overload: %v", restingUntil.m)
	}
}

func TestCodexOneAccountOverloadLeavesSecondAttemptToClient(t *testing.T) {
	o := &overloadedBackend{replies: []reply{{529, "application/json", overloadedStatus}, {200, "", codexAnswer}}}
	oneCodexAccount(t, o)
	code, body := codexPost(t, oneAccountTurn)
	if code != 529 || body != overloadedStatus || o.asked() != 1 {
		t.Fatalf("%d %q, asked %d times", code, body, o.asked())
	}
	code, body = codexPost(t, oneAccountTurn)
	if code != 200 || !strings.Contains(body, "hello") || o.asked() != 2 {
		t.Fatalf("client follow-up: %d %s, %d asks", code, body, o.asked())
	}
	rows := usageRows(t, "", 2)
	if len(rows) != 2 || rows[0].RouteID == 0 || rows[0].RouteID == rows[1].RouteID || rows[0].HandedOn || rows[0].Status != 529 || rows[1].Status != 200 || rows[0].RetriedRequest() || rows[1].RetriedRequest() {
		t.Fatalf("usage should show two independent requests: %+v", rows)
	}
	if !bytes.Equal(o.bodies[0], o.bodies[1]) {
		t.Fatalf("asked again with another body:\n%s\n%s", o.bodies[0], o.bodies[1])
	}
	for _, k := range []string{"Authorization", "Chatgpt-Account-Id"} {
		if o.heads[0].Get(k) == "" || o.heads[0].Get(k) != o.heads[1].Get(k) {
			t.Fatalf("%s: %q then %q", k, o.heads[0].Get(k), o.heads[1].Get(k))
		}
	}
	noneResting(t)
}

func TestCodexOneAccountStreamOverloadEndsStream(t *testing.T) {
	failed := reply{200, "", sse(append(slices.Clone(overloadedLead), overloadedFailed)...)}
	o := &overloadedBackend{replies: []reply{failed, {200, "", codexAnswer}}}
	oneCodexAccount(t, o)
	code, body := codexPost(t, oneAccountTurn)
	if code != 200 || strings.Contains(body, "hello") || !strings.Contains(body, "server_is_overloaded") || o.asked() != 1 {
		t.Fatalf("%d %q, asked %d times", code, body, o.asked())
	}
	// the answer's frames go with it, once
	if strings.Count(body, "event: response.created") != 1 {
		t.Fatalf("frames: %q", body)
	}
	noneResting(t)
}

func TestCodexOneAccountOverloadBounded(t *testing.T) {
	for name, failed := range map[string]reply{
		"status": {529, "application/json", overloadedStatus},
		"stream": {200, "", sse(append(slices.Clone(overloadedLead), overloadedFailed)...)},
	} {
		t.Run(name, func(t *testing.T) {
			o := &overloadedBackend{replies: []reply{failed}}
			oneCodexAccount(t, o)
			code, body := codexPost(t, oneAccountTurn)
			if o.asked() != 1 || !strings.Contains(body, "server_is_overloaded") {
				t.Fatalf("%d %q, asked %d times", code, body, o.asked())
			}
			if code != failed.code {
				t.Fatalf("status %d, the backend's %d", code, failed.code)
			}
			noneResting(t)
		})
	}
}

func TestCodexOneAccountOverloadIgnoresLegacyFallback(t *testing.T) {
	for name, failed := range map[string]reply{
		"status": {529, "application/json", overloadedStatus},
		"stream": {200, "", sse(append(slices.Clone(overloadedLead), overloadedFailed)...)},
	} {
		t.Run(name, func(t *testing.T) {
			o := &overloadedBackend{replies: []reply{failed}}
			oneCodexAccount(t, o)
			fb := &scripted{replies: []reply{{200, "text/event-stream", sse(
				`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"from the fallback"}`,
				`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"f1","status":"completed","output":[]}}`)}}}
			responsesOn(t, "fb", fb)
			if err := provider.Save(provider.Provider{ID: "codex", Fallback: []string{"fb/m"}}); err != nil {
				t.Fatal(err)
			}
			code, body := codexPost(t, oneAccountTurn)
			if code != failed.code || strings.Contains(body, "from the fallback") || !strings.Contains(body, "server_is_overloaded") {
				t.Fatalf("%d %q", code, body)
			}
			if o.asked() != 1 || fb.n != 0 {
				t.Fatalf("ChatGPT asked %d times, the fallback %d", o.asked(), fb.n)
			}
			noneResting(t)
		})
	}
}

func TestCodexOneAccountRefusalNotAskedAgain(t *testing.T) {
	o := &overloadedBackend{replies: []reply{{400, "application/json", `{"error":{"type":"invalid_request_error","message":"Unsupported parameter: foo"}}`}}}
	oneCodexAccount(t, o)
	code, body := codexPost(t, oneAccountTurn)
	if code != 400 || !strings.Contains(body, "Unsupported parameter") || o.asked() != 1 {
		t.Fatalf("%d %q, asked %d times", code, body, o.asked())
	}
}

func TestCodexOneAccountOverloadAfterStreamStart(t *testing.T) {
	watchFast(t)
	for _, withFallback := range []bool{false, true} {
		codexSignedIn(t)
		slow := &slowFrames{wait: 150 * time.Millisecond, then: func(int) string { return sse(overloadedFailed) }}
		up := httptest.NewServer(slow)
		t.Cleanup(up.Close)
		was := provider.CodexBase
		provider.CodexBase = up.URL + "/backend-api/codex"
		t.Cleanup(func() { provider.CodexBase = was })
		fb := &scripted{replies: []reply{{200, "text/event-stream", sse(
			`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"from the fallback"}`,
			`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"f1","status":"completed","output":[]}}`)}}}
		if withFallback {
			responsesOn(t, "fb", fb)
			if err := provider.Save(provider.Provider{ID: "codex", Fallback: []string{"fb/m"}}); err != nil {
				t.Fatal(err)
			}
		}
		code, body := codexPost(t, oneAccountTurn)
		slow.mu.Lock()
		asked := slow.n
		slow.mu.Unlock()
		if code != 200 || asked != 1 || fb.n != 0 || strings.Contains(body, "from the fallback") || strings.Count(body, "server_is_overloaded") != 1 || strings.Count(body, "event: response.created") != 1 || strings.Count(body, "event: response.failed") != 1 {
			t.Fatalf("legacy fallback %v: %d %q, upstream %d, fallback %d", withFallback, code, body, asked, fb.n)
		}
		noneResting(t)
	}
}

func TestCodexOneAccountOverloadDoesNotBlockNewRequests(t *testing.T) {
	for name, failed := range map[string]reply{
		"status": {529, "application/json", overloadedStatus},
		"stream": {200, "", sse(append(slices.Clone(overloadedLead), overloadedFailed)...)},
	} {
		t.Run(name, func(t *testing.T) {
			o := &overloadedBackend{replies: append(slices.Repeat([]reply{failed}, 3), reply{200, "", codexAnswer})}
			oneCodexAccount(t, o)
			for i, body := range []string{oneAccountTurn, oneAccountTurn, `{"model":"gpt-5.4","stream":true,"input":"ping"}`} {
				rec := httptest.NewRecorder()
				codexServe(rec, body)
				if rec.Code != failed.code || !strings.Contains(rec.Body.String(), "server_is_overloaded") || rec.Header().Get("Retry-After") != "" || o.asked() != i+1 {
					t.Fatalf("turn %d: %d %s, asked %d times", i+1, rec.Code, rec.Body, o.asked())
				}
				noneResting(t)
			}

			code, body := codexPost(t, oneAccountTurn)
			if code != 200 || !strings.Contains(body, "hello") || o.asked() != 4 {
				t.Fatalf("answer: %d %q", code, body)
			}
			noneResting(t)
		})
	}
}

func TestCodexOneAccountBusyNotOverloadedRestsNot(t *testing.T) {
	o := &overloadedBackend{replies: []reply{{500, "application/json", `{"error":{"type":"server_error","message":"internal error"}}`}}}
	oneCodexAccount(t, o)
	codexPost(t, oneAccountTurn)
	codexPost(t, oneAccountTurn)
	if o.asked() != 2 {
		t.Fatalf("asked %d times", o.asked())
	}
	noneResting(t)
}
