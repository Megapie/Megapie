package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// Write the JSON an older build saved. It must not change the forwarding path.
func legacyOptions(t *testing.T, options map[string]any) {
	t.Helper()
	b, err := json.Marshal(settings.Load())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for k, v := range options {
		m[k] = v
	}
	b, err = json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	f := settings.Path()
	if err := os.MkdirAll(filepath.Dir(f), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func retryRulesSet(t *testing.T, count int, retry, pass string) {
	t.Helper()
	m := map[string]any{"retryCodes": retry, "passCodes": pass}
	if count >= 0 {
		m["retryCount"] = count
	}
	legacyOptions(t, m)
}

// loneWith saves a as scriptedLone does, with edit applied first.
func loneWith(t *testing.T, a *scripted, edit func(*provider.Provider)) {
	t.Helper()
	scriptedLone(t, a)
	p, err := provider.Find("a")
	if err != nil {
		t.Fatal(err)
	}
	edit(p)
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
}

const (
	hiChat   = `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`
	busy502  = `{"error":{"message":"upstream busy"}}`
	vendor4x = `{"error":{"message":"something about this request went wrong"}}`
)

// The count is how many times the request is asked again: more than
// magpie's two, or none.
func TestRetryCountIsIgnored(t *testing.T) {
	for _, x := range []struct{ count, asks int }{{5, 1}, {1, 1}, {0, 1}} {
		fresh(t)
		retryRulesSet(t, x.count, "", "")
		a := &scripted{replies: []reply{{502, "", busy502}}}
		scriptedLone(t, a)
		if code, out := postAs(t, New(), "", hiChat); code != 502 || a.n != x.asks || out != busy502 {
			t.Errorf("count %d: %d after %d asks, want 502 after %d: %s", x.count, code, a.n, x.asks, out)
		}
	}
}

func TestPassCodesStopTheRoute(t *testing.T) {
	for _, tc := range []struct {
		name, pass    string
		first, second reply
		want          int
		message       string
		bCalls        int
	}{
		{"same account", "400", reply{400, "", `{"error":{"message":"max_tokens must be greater than or equal to 16"}}`}, reply{200, "", chatOK}, 400, "max_tokens", 0},
		{"next provider", "413", reply{413, "", `{"error":{"message":"too big for a"}}`}, reply{200, "", chatOK}, 413, "too big for a", 0},
		{"earlier error", "429", reply{502, "", busy502}, reply{429, "", `{"error":{"message":"insufficient quota on b"}}`}, 502, "upstream busy", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			retryRulesSet(t, 2, "", tc.pass)
			a := &scripted{replies: []reply{tc.first, {200, "", chatOK}}}
			b := &scripted{replies: []reply{tc.second}}
			scriptedOn(t, "a", provider.Chat, a)
			scriptedOn(t, "b", provider.Chat, b)
			setOwnFallback(t, "a", "b/m")
			code, out := postAs(t, New(), "", `{"model":"a/m","max_tokens":1,"messages":[{"role":"user","content":"hi"}]}`)
			if code != tc.want || !strings.Contains(out, tc.message) || a.n != 1 || b.n != tc.bCalls {
				t.Fatalf("got %d, calls a=%d b=%d, body %s", code, a.n, b.n, out)
			}
		})
	}
}

func TestPassCodesStopSideRoutes(t *testing.T) {
	for _, tt := range []struct{ path, op, model, body string }{
		{"/v1/embeddings", "embeddings", "embed-1", `{"model":"auto/embed-1","input":"hi"}`},
		{"/v1/rerank", "rerank", "rerank-1", `{"model":"auto/rerank-1","query":"q","documents":["a","b"]}`},
		{"/v1/systemone", "", "jev-latest", `{"model":"auto/jev-latest","state":{"message":"hi"},"questions":{"intent":{"type":"choice"}}}`},
		{"/v1/images/generations", "generate_content", "gpt-image-1", `{"model":"auto/gpt-image-1","prompt":"a MegaPie"}`},
		{"/v1/videos", "generate_content", "sora-2", `{"model":"auto/sora-2","prompt":"a MegaPie"}`},
	} {
		t.Run(tt.path, func(t *testing.T) {
			fresh(t)
			retryRulesSet(t, -1, "503", "502-504")
			var sent atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !asksTheVendor(r) {
					listsVideo(w, r)
					return
				}
				sent.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(503)
				w.Write([]byte(busy502))
			}))
			defer up.Close()
			for _, id := range []string{"left", "right"} {
				p := provider.Provider{ID: id, Name: id, Key: "key-" + id, Chat: up.URL + "/v1", Models: []string{tt.model}}
				switch tt.model {
				case "jev-latest":
					p.Chat, p.Decide = "", up.URL+"/v1"
				case "sora-2":
					p.Models = nil
					saveFetched(t, p)
					continue
				}
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			orderedTestGroup(t, tt.model, "left/"+tt.model, "right/"+tt.model)
			s := New()
			rec := keysCall(s.Handler(), "POST", tt.path, fromHere, "", tt.body)
			tr, row := oneSideRoute(t, s, tt.op)
			if rec.Code != 503 || !strings.Contains(rec.Body.String(), "upstream busy") || sent.Load() != 1 || len(tr.Tries) != 1 || tr.Tries[0].Rest != nil || row.Status != 503 || row.Provider != "left" || row.RetriedRequest() {
				t.Fatalf("got %d %s, sent %d, %d tries, usage %s %d, retried %v", rec.Code, rec.Body, sent.Load(), len(tr.Tries), row.Provider, row.Status, row.RetriedRequest())
			}
		})
	}
}

func setPassDuringRequest(t *testing.T, codes string) {
	t.Helper()
	legacyOptions(t, map[string]any{"passCodes": codes})
}

func TestEmbeddingRetryRules(t *testing.T) {
	for _, tt := range []struct {
		name                string
		status              int
		retry, pass, during string
	}{
		{"bad input", 400, "", "", ""},
		{"provider lists it", 418, "418", "", ""},
		{"provider overrides global pass", 503, "", "429", ""},
		{"pass added during request", 502, "", "", "502"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, lib := shelved(t)
			retryRulesSet(t, -1, "", "503")
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.during != "" {
					setPassDuringRequest(t, tt.during)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				w.Write([]byte(vendor4x))
			}))
			defer up.Close()
			if err := provider.Save(provider.Provider{ID: "first", Name: "First", Chat: up.URL + "/v1", Key: "test-key", Models: []string{"embed-1"}, RetryCodes: tt.retry, PassCodes: tt.pass}); err != nil {
				t.Fatal(err)
			}
			orderedTestGroup(t, "embed-1", "first/embed-1", "lib/embed-1")
			const path = "/v1/embeddings"
			code, body := postRetrieval(t, s, path, `{"model":"auto/embed-1","input":"hi"}`)
			if second := lib.got(path); code != tt.status || body != vendor4x || len(second) != 0 {
				t.Fatalf("got %d %s, second vendor saw %d calls", code, body, len(second))
			}
		})
	}
}

func TestPassCodesBeforeErrorTranslation(t *testing.T) {
	b := &bareOpenCode{refusals: 1, replies: []bareReply{{200, openCodeServed}}}
	s := openCodeGoOf(t, b)
	retryRulesSet(t, -1, "", "400")
	code, out := postChat(t, s)
	if code != 400 || b.went() != 1 || out != openCodeBareBody {
		t.Fatalf("got %d after %d sends: %s", code, b.went(), out)
	}
}

func TestPassCodesBeforeRefit(t *testing.T) {
	fresh(t)
	retryRulesSet(t, -1, "", "400")
	a := &scripted{replies: []reply{{400, "", arkOnly("temperature", "0.6")}, {200, "", chatOK}}}
	scriptedLone(t, a)
	code, out := postAs(t, New(), "", `{"model":"a/m","temperature":0.2,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 400 || a.n != 1 {
		t.Fatalf("got %d after %d sends: %s", code, a.n, out)
	}
}

func TestPassCodesAfterRefit(t *testing.T) {
	fresh(t)
	retryRulesSet(t, -1, "", "400")
	const objectRefused = `{"error":{"message":"This response_format type is unavailable now","type":"invalid_request_error"}}`
	a := &scripted{replies: []reply{{422, "", mimoSchemaRefusal}, {400, "", objectRefused}, {200, "", chatOK}}}
	scriptedLone(t, a)
	code, out := postAs(t, New(), "", strings.Replace(sdkChatParse, "%s", "a/m", 1))
	if code != 422 || a.n != 1 || out != mimoSchemaRefusal {
		t.Fatalf("got %d after %d sends: %s", code, a.n, out)
	}
}

func TestPassCodesBetweenRefits(t *testing.T) {
	fresh(t)
	retryRulesSet(t, -1, "", "400")
	a := &scripted{replies: []reply{{422, "", arkOnly("temperature", "0.6")}, {400, "", openAIRefusal}, {200, "", chatOK}}}
	scriptedLone(t, a)
	code, out := postAs(t, New(), "", `{"model":"a/m","temperature":0.2,"max_tokens":20,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 422 || a.n != 1 || out != arkOnly("temperature", "0.6") {
		t.Fatalf("got %d after %d sends: %s", code, a.n, out)
	}
}

func TestPassCodesBetweenAuthAttempts(t *testing.T) {
	fresh(t)
	retryRulesSet(t, -1, "", "403")
	const both = `{"error":{"message":"x-api-key and Authorization headers cannot both be sent"}}`
	a := &scripted{replies: []reply{{401, "", both}, {403, "", vendor4x}, {200, "", chatOK}}}
	scriptedOn(t, "a", provider.Anthropic, a)
	code, out := post(t, "/v1/messages", `{"model":"a/m","max_tokens":20,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 401 || a.n != 1 || out != both {
		t.Fatalf("got %d after %d sends: %s", code, a.n, out)
	}
}

func TestPassCodesBeforeRelayAuth(t *testing.T) {
	for _, tt := range []struct{ path, body string }{
		{"/v1/chat/completions", `{"model":"gm/google/gemini-4-neon","messages":[{"role":"user","content":"hi"}]}`},
		{"/v1beta/models/gm/google/gemini-4-neon:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	} {
		t.Run(tt.path, func(t *testing.T) {
			fresh(t)
			provider.ForgetGeminiBearers()
			t.Cleanup(provider.ForgetGeminiBearers)
			relay := &gmiRelay{}
			up := httptest.NewServer(relay)
			defer up.Close()
			if err := provider.Save(provider.Provider{ID: "gm", Name: "GMI", Key: "gmi-key", Gemini: up.URL + "/v1beta", Models: []string{"google/gemini-4-neon"}, PassCodes: "401"}); err != nil {
				t.Fatal(err)
			}
			code, body := post(t, tt.path, tt.body)
			if asks := relay.take(); code != 401 || !strings.Contains(body, "missing_token") || len(asks) != 1 || asks[0].auth != "" {
				t.Fatalf("got %d after %d calls: %s", code, len(asks), body)
			}
		})
	}
}

// A code to pass goes to the agent as the vendor said it: not asked
// again, nor handed to a group's next member.
func TestPassCodesReachTheAgentAtOnce(t *testing.T) {
	fresh(t)
	retryRulesSet(t, 5, "", "502, 520-529")
	a := &scripted{replies: []reply{{502, "", busy502}, {200, "", chatOK}}}
	scriptedLone(t, a)
	if code, out := postAs(t, New(), "", hiChat); code != 502 || a.n != 1 || !strings.Contains(out, "upstream busy") {
		t.Errorf("a 502 to pass: %d after %d asks: %s", code, a.n, out)
	}

	fresh(t)
	retryRulesSet(t, -1, "", "502")
	a = &scripted{replies: []reply{{502, "", busy502}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	scriptedOn(t, "a", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	if code, out := postAs(t, New(), "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`); code != 502 || a.n != 1 || b.n != 0 {
		t.Errorf("a group's 502 to pass: %d (a %d, b %d): %s", code, a.n, b.n, out)
	}
	restingUntil.Lock()
	for k := range restingUntil.note {
		t.Errorf("%s rests for a code passed on", k)
	}
	restingUntil.Unlock()
}

func TestLegacyProviderRulesDoNotRepeat(t *testing.T) {
	for _, status := range []int{400, 401, 404, 409, 429, 500, 502, 503, 529} {
		fresh(t)
		retryRulesSet(t, 5, "400-599", "")
		first := `{"error":{"code":"upstream","message":"first"}}`
		if status == 404 {
			first = `{"error":{"message":"The model m does not exist"}}`
		}
		a := &scripted{replies: []reply{{status, "application/json", first}, {200, "", chatOK}}}
		loneWith(t, a, func(p *provider.Provider) {
			n := 3
			p.RetryCount = &n
			p.RetryCodes = "400-599"
		})
		code, out := postAs(t, New(), "", hiChat)
		if code != status || out != first || a.n != 1 {
			t.Errorf("%d: %d requests, got %d %s", status, a.n, code, out)
		}
	}
}

func TestParseCodes(t *testing.T) {
	spans, err := settings.ParseCodes(" 429，500-503; 529 ")
	if err != nil || !settings.CodesHave(spans, 429) || !settings.CodesHave(spans, 502) || settings.CodesHave(spans, 504) || !settings.CodesHave(spans, 529) {
		t.Errorf("%v %v", spans, err)
	}
	for _, bad := range []string{"200", "600", "503-500", "5xx", "429-"} {
		if _, err := settings.ParseCodes(bad); err == nil {
			t.Errorf("%q read as codes", bad)
		}
	}
}

func TestCountTokensPassesErrors(t *testing.T) {
	const limited = `{"type":"error","error":{"type":"rate_limit_error","message":"first key limited"}}`
	for _, tc := range []struct {
		name, pass, body string
		status           int
	}{
		{"limited", "429", limited, 429},
		{"all", "", limited, 429},
		{"unsupported", "404", `{"error":{"message":"not found"}}`, 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			a := &scripted{
				replies: []reply{{tc.status, "", tc.body}, {200, "", `{"input_tokens":17}`}},
				limited: http.Header{"Retry-After": {"60"}},
			}
			up := httptest.NewServer(a)
			defer up.Close()
			p := provider.Provider{
				ID: "count", Name: "Count", Anthropic: up.URL, Models: []string{"m"},
				Key: "k-one", Keys: []provider.KeyAccount{{Key: "k-two"}}, Routing: provider.Ordered,
				PassErrors: tc.pass == "", PassCodes: tc.pass,
			}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			const body = `{"model":"count/m","messages":[{"role":"user","content":"hi"}]}`
			w := keysCall(New().Handler(), "POST", "/v1/messages/count_tokens", fromHere, "", body)
			if w.Code != tc.status || w.Body.String() != tc.body || a.n != 1 || tc.status == 429 && w.Header().Get("Retry-After") != "60" {
				t.Errorf("got %d %s after %d sends, Retry-After %q", w.Code, w.Body, a.n, w.Header().Get("Retry-After"))
			}
			if restedAny("count#" + provider.KeyID("k-one")) {
				t.Error("passed count put key at rest")
			}
		})
	}
}

func TestSlowHTTPErrorPreservesClientHeaders(t *testing.T) {
	for _, tc := range []struct {
		name, code, after, ms string
		proto                 provider.Protocol
	}{
		{"quota", "insufficient_quota", "", "", provider.Responses},
		{"rate", "rate_limit_exceeded", "11", "10500", provider.Responses},
		{"capped", "rate_limit_exceeded", "11", "10500", provider.Responses},
		{"translated", "insufficient_quota", "11", "10500", provider.Chat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			quietFast(t)
			retryRulesSet(t, 3, "429", "429")
			if tc.name == "capped" {
				capRetryAfterOn(t, 2)
			}
			var calls atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				time.Sleep(5 * watchEvery)
				if tc.after != "" {
					w.Header().Set("Retry-After", tc.after)
					w.Header().Set("Retry-After-Ms", "10500")
					w.Header().Set("X-Request-ID", "req-held")
					w.Header().Set("X-Should-Retry", "false")
				}
				w.Header().Set("Set-Cookie", "private-data")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(429)
				w.Write([]byte(`{"error":{"type":"account_error","code":"` + tc.code + `","message":"Too Many Requests","headers":{"Authorization":"private-data"}}}`))
			}))
			t.Cleanup(up.Close)
			p := provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}}
			if tc.proto == provider.Responses {
				p.Responses = up.URL
			} else {
				p.Chat = up.URL + "/v1"
			}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			s := New()
			code, headers, body := askCodexStream(t, s, "a/m", codexUA)
			if code != 429 || !strings.HasPrefix(headers.Get("Content-Type"), "application/json") || strings.Contains(body, "private-data") || headers.Get("Set-Cookie") != "" || headers.Get("Authorization") != "" {
				t.Fatalf("got %d %v %s", code, headers, body)
			}
			failure := gjson.Get(body, "error")
			if failure.Get("code").String() != tc.code || failure.Get("type").String() != "account_error" || failure.Get("message").String() != "Too Many Requests" {
				t.Errorf("passed error changed: %s", failure)
			}
			if headers.Get("Retry-After") != tc.after || headers.Get("Retry-After-Ms") != tc.ms || failure.Get("headers.Authorization").Exists() {
				t.Errorf("retry advice changed: %v %s", headers, failure)
			}
			if tc.after != "" && (headers.Get("X-Request-Id") != "req-held" || headers.Get("X-Should-Retry") != "false") {
				t.Errorf("client lost error headers: %v", headers)
			}
			if calls.Load() != 1 || lastRoute(s).Status != 429 || restedAny("a") {
				t.Errorf("got %d requests, route %v", calls.Load(), lastRoute(s))
			}
		})
	}
}

func TestPassedRetryHeaders(t *testing.T) {
	fresh(t)
	retryRulesSet(t, 1, "429", "429")
	a := &scripted{replies: []reply{{429, "", `{"error":{"code":"rate_limit_exceeded","message":"slow down"}}`}}, limited: http.Header{"Retry-After": {"11"}, "Retry-After-Ms": {"10500"}}}
	scriptedOn(t, "a", provider.Responses, a)
	w := keysCall(New().Handler(), "POST", "/v1/responses", fromHere, "", `{"model":"a/m","input":"hi"}`)
	if w.Code != 429 || w.Header().Get("Retry-After") != "11" || w.Header().Get("Retry-After-Ms") != "10500" || a.n != 1 {
		t.Fatalf("got %d %s, sent %d", w.Code, w.Header(), a.n)
	}
}

func TestPassCodesInStream(t *testing.T) {
	const frame = `data: {"error":{"type":"upstream_error","message":"busy now","status":429}}`
	part := "data: " + chatText("kimi-k3", "partial")
	first := reply{200, "text/event-stream", sse(frame)}
	later := reply{200, "text/event-stream", sse(part, frame)}
	cut := reply{200, "text/event-stream", sse(part, `data: {"error":{"message":"connection lost"}}`)}
	limited := reply{429, "", `{"error":{"type":"rate_limit_error","message":"busy now"}}`}
	for _, tc := range []struct {
		name, path string
		replies    []reply
		partial    bool
	}{
		{"first", "/v1/chat/completions", []reply{first}, false},
		{"later", "/v1/chat/completions", []reply{later}, true},
		{"translated", "/v1/messages", []reply{later}, true},
		{"continuation", "/v1/messages", []reply{cut, limited}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			retryRulesSet(t, -1, "", "429")
			a := &scripted{replies: tc.replies}
			loneWith(t, a, func(p *provider.Provider) { p.Models = []string{"kimi-k3"} })
			s := New()
			const body = `{"model":"a/kimi-k3","max_tokens":32000,"stream":true,"messages":[{"role":"user","content":"hi"}]}`
			w := keysCall(s.Handler(), "POST", tc.path, fromHere, "", body)
			out := w.Body.String()
			msg, status := "busy now", 429
			if tc.name == "continuation" {
				msg, status = "connection lost", 200
			}
			if w.Code != 200 || a.n != 1 || !strings.Contains(out, msg) || strings.Contains(out, "partial") != tc.partial {
				t.Errorf("got %d %s after %d sends", w.Code, w.Body, a.n)
			}
			if restedAny("a") {
				t.Error("passed stream error put key at rest")
			}
			routes := s.Trace(t.Context(), 0, 0).Routes
			if len(routes) != 1 {
				t.Fatalf("got %d routes, want 1", len(routes))
			}
			route := routes[0]
			if route.Status != status || len(route.Tries) != 1 || route.Tries[0].Status != status || route.Tries[0].Rest != nil {
				t.Errorf("expected one error with no rest, got %d with tries %+v", route.Status, route.Tries)
			}
		})
	}
}

func TestRetryRulesDuringRequest(t *testing.T) {
	const both = `{"error":{"message":"x-api-key and Authorization headers cannot both be sent"}}`
	const message = `{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"hello"}]}`
	for _, tc := range []struct {
		name, path, ask, pass string
		refused, served       reply
	}{
		{"parameters", "/v1/chat/completions", `{"model":"a/m","temperature":0.2,"messages":[{"role":"user","content":"hi"}]}`, "400", reply{400, "", arkOnly("temperature", "0.6")}, reply{200, "", chatOK}},
		{"credentials", "/v1/messages", `{"model":"a/m","max_tokens":20,"messages":[{"role":"user","content":"hi"}]}`, "401", reply{401, "", both}, reply{200, "", message}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			retryRulesSet(t, -1, "", tc.pass)
			a := &scripted{replies: []reply{tc.refused, tc.refused, tc.served}}
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if a.n == 0 {
					setPassDuringRequest(t, "")
				}
				a.ServeHTTP(w, r)
			}))
			defer up.Close()
			p := provider.Provider{ID: "a", Name: "A", Key: "test-key", Models: []string{"m"}, Chat: up.URL + "/v1", Anthropic: up.URL}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			h := New().Handler()
			first := keysCall(h, "POST", tc.path, fromHere, "", tc.ask)
			if first.Code != tc.refused.code || first.Body.String() != tc.refused.body || a.n != 1 {
				t.Fatalf("in flight: got %d %s after %d sends", first.Code, first.Body, a.n)
			}
			next := keysCall(h, "POST", tc.path, fromHere, "", tc.ask)
			if next.Code != tc.refused.code || next.Body.String() != tc.refused.body || a.n != 2 {
				t.Fatalf("next request: got %d %s after %d sends total", next.Code, next.Body, a.n)
			}
		})
	}
}
