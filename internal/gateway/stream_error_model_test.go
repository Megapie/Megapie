package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// streamModels is every "model" the data lines of an SSE body hold, at
// any depth.
func streamModels(t *testing.T, body string) []string {
	t.Helper()
	var models []string
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if m, ok := v["model"].(string); ok {
				models = append(models, m)
			}
			for _, x := range v {
				walk(x)
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	for _, line := range strings.Split(body, "\n") {
		d, ok := strings.CutPrefix(line, "data: ")
		if !ok || d == "[DONE]" {
			continue
		}
		var v any
		if err := json.Unmarshal([]byte(d), &v); err != nil {
			t.Fatalf("a data line that isn't JSON: %q", d)
		}
		walk(v)
	}
	return models
}

func lateUpstream(t *testing.T, x reply) *httptest.Server {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		time.Sleep(5 * watchEvery)
		if x.code != 0 {
			w.Header().Set("Content-Type", x.ctype)
			w.WriteHeader(x.code)
			io.WriteString(w, x.body)
			return
		}
		if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
			c.Close()
		}
	}))
	t.Cleanup(up.Close)
	return up
}

// An error sent in a stream already begun names the model the agent
// asked for wherever its protocol says one ahead of it (#3728). Chat's
// first chunk went with "model":"", which fx takes for a broken chunk:
// it stopped there and never read the error after it. Anthropic's
// message_start and Responses' response.created, response.in_progress and
// response.failed had it empty too. Gemini's error says no model.
func TestStreamErrorNamesTheModel(t *testing.T) {
	const asked = "codex/gpt-6.1-sol"
	for _, c := range []struct {
		proto provider.Protocol
		named bool // the protocol says a model ahead of the error
	}{
		{provider.Chat, true},
		{provider.Anthropic, true},
		{provider.Responses, true},
		{provider.Gemini, false},
	} {
		rec := httptest.NewRecorder()
		streamError(rec, c.proto, asked, http.StatusBadGateway, `Post "https://chatgpt.com/backend-api/codex/responses": EOF`)
		body := rec.Body.String()
		models := streamModels(t, body)
		if c.named && len(models) == 0 {
			t.Errorf("%s: no model named: %s", c.proto, body)
		}
		if !c.named && len(models) > 0 {
			t.Errorf("%s: names %q, want none: %s", c.proto, models, body)
		}
		for _, m := range models {
			if m != asked {
				t.Errorf("%s: model %q, want %q: %s", c.proto, m, asked, body)
			}
		}
		if !strings.Contains(body, "EOF") {
			t.Errorf("%s: the error isn't in the stream: %s", c.proto, body)
		}
	}
}

func TestChatWaitsForHTTPResponse(t *testing.T) {
	for _, c := range []struct {
		name  string
		model string
		x     reply
	}{
		{"gone", "a/m", reply{}},
		{"gone, at an effort", "a/m:high", reply{}},
		{"502", "a/m", reply{http.StatusBadGateway, "application/json", `{"error":{"message":"upstream connect error","type":"upstream_error"}}`}},
		{"413", "a/m", reply{http.StatusRequestEntityTooLarge, "application/json", `{"error":{"message":"request entity too large","type":"invalid_request_error"}}`}},
		{"a 200 that isn't a stream", "a/m", reply{http.StatusOK, "text/html", "<html><body>down for maintenance</body></html>"}},
		{"a 200 JSON that isn't a reply", "a/m", reply{http.StatusOK, "application/json", `{"status":"ok"}`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			quietFast(t)
			fresh(t)
			heard := make(chan struct{})
			up := lateUpstream(t, c.x)
			if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Chat: up.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
			s := New()
			code, body, _ := askChat(t, s, c.model, heard)
			want := c.x.code
			if want == 0 || c.x.ctype == "text/html" {
				want = 502
			}
			if r := lastRoute(s); len(r.Tries) != 1 || r.Status != want || code != want || strings.Contains(body, ": keepalive") {
				t.Fatalf("expected HTTP %d, got %d %s, route status %d, tries %d", want, code, body, r.Status, len(r.Tries))
			}
			switch {
			case c.x.code == 0:
				if !strings.Contains(gjson.Get(body, "error.message").String(), "EOF") {
					t.Fatalf("missing EOF: %q", body)
				}
			case c.x.ctype == "text/html":
				if !strings.Contains(gjson.Get(body, "error.message").String(), "web page") {
					t.Fatalf("missing invalid page error: %q", body)
				}
			case body != c.x.body:
				t.Errorf("changed reply: %q, want %q", body, c.x.body)
			}
		})
	}
}

func TestChatCodexDisconnectBeforeHeaders(t *testing.T) {
	quietFast(t)
	codexSignedIn(t)
	heard := make(chan struct{})
	up := lateUpstream(t, reply{})
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	code, body, _ := askChat(t, New(), "codex/gpt-5.5", heard)
	if code != 502 || strings.Contains(body, ": keepalive") || !strings.Contains(body, "EOF") {
		t.Fatalf("the error isn't the backend's EOF: %q", body)
	}
}

func TestSlowCodexErrorKeepsHTTPStatus(t *testing.T) {
	quietFast(t)
	codexSignedIn(t)
	var mu sync.Mutex
	asked := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		mu.Lock()
		asked++
		mu.Unlock()
		time.Sleep(5 * watchEvery)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(529)
		io.WriteString(w, overloadedStatus)
	}))
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	code, body := codexPost(t, oneAccountTurn)
	if code != 529 || body != overloadedStatus {
		t.Fatalf("native Codex: %d %s", code, body)
	}
	s := New()
	rec := keysCall(s.Handler(), "POST", "/v1/responses", fromHere, "", `{"model":"codex/gpt-5.5","stream":true,"input":"ping"}`)
	code, body = rec.Code, rec.Body.String()
	mu.Lock()
	defer mu.Unlock()
	if asked != 2 || code != 529 || body != overloadedStatus {
		t.Fatalf("Responses: %d %q, asked %d", code, body, asked)
	}
}
