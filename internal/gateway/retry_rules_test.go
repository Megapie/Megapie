package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// The retry rules HeavenZhi asked for (#10287, on X): a count of asks
// again, codes to retry and codes handed to the agent at once, in
// Settings and over them a provider's own.

// retryRulesSet sets Settings' retry rules for the test, count -1 for none.
func retryRulesSet(t *testing.T, count int, retry, pass string) {
	t.Helper()
	s := settings.Load()
	s.RetryCount = nil
	if count >= 0 {
		s.RetryCount = &count
	}
	s.RetryCodes, s.PassCodes = retry, pass
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
}

// fastPauses makes each pause between asks a millisecond.
func fastPauses(t *testing.T) {
	pause := retryPause
	retryPause = time.Millisecond
	t.Cleanup(func() { retryPause = pause })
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
func TestRetryCountIsHonoured(t *testing.T) {
	for _, x := range []struct{ count, asks int }{{5, 6}, {1, 2}, {0, 1}} {
		fresh(t)
		fastPauses(t)
		retryRulesSet(t, x.count, "", "")
		a := &scripted{replies: []reply{{502, "", busy502}}}
		scriptedLone(t, a)
		if code, out := postAs(t, New(), "", hiChat); code != 502 || a.n != x.asks {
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
		{"earlier error", "429", reply{502, "", busy502}, reply{429, "", `{"error":{"message":"insufficient quota on b"}}`}, 429, "insufficient quota on b", 1},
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
		{"/v1/embeddings", "embeddings", "embed-1", `{"model":"group/pair","input":"hi"}`},
		{"/v1/rerank", "rerank", "rerank-1", `{"model":"group/pair","query":"q","documents":["a","b"]}`},
		{"/v1/systemone", "", "jev-latest", `{"model":"group/pair","state":{"message":"hi"},"questions":{"intent":{"type":"choice"}}}`},
		{"/v1/images/generations", "generate_content", "gpt-image-1", `{"model":"group/pair","prompt":"a MegaPie"}`},
		{"/v1/videos", "generate_content", "sora-2", `{"model":"group/pair","prompt":"a MegaPie"}`},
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
			if err := provider.SaveGroup(provider.Group{ID: "pair", Name: "pair", Members: []string{"left/" + tt.model, "right/" + tt.model}, Routing: provider.Ordered}); err != nil {
				t.Fatal(err)
			}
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
	s := settings.Load()
	s.PassCodes = codes
	if err := settings.Save(s); err != nil {
		t.Error(err)
	}
}

func TestEmbeddingRetryRules(t *testing.T) {
	for _, tt := range []struct {
		name                string
		status              int
		retry, pass, during string
		want, calls         int
	}{
		{"bad input", 400, "", "", "", 400, 0},
		{"provider lists it", 418, "418", "", "", 200, 1},
		{"provider overrides global pass", 503, "", "429", "", 200, 1},
		{"pass added during request", 502, "", "", "502", 200, 1},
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
			if err := provider.SaveGroup(provider.Group{ID: "pair", Name: "Pair", Members: []string{"first/embed-1", "lib/embed-1"}, Routing: provider.Ordered}); err != nil {
				t.Fatal(err)
			}
			const path = "/v1/embeddings"
			code, body := postRetrieval(t, s, path, `{"model":"group/pair","input":"hi"}`)
			if second := lib.got(path); code != tt.want || len(second) != tt.calls {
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
	if code != 400 || a.n != 2 || out != objectRefused {
		t.Fatalf("got %d after %d sends: %s", code, a.n, out)
	}
}

func TestPassCodesBetweenRefits(t *testing.T) {
	fresh(t)
	retryRulesSet(t, -1, "", "400")
	a := &scripted{replies: []reply{{422, "", arkOnly("temperature", "0.6")}, {400, "", openAIRefusal}, {200, "", chatOK}}}
	scriptedLone(t, a)
	code, out := postAs(t, New(), "", `{"model":"a/m","temperature":0.2,"max_tokens":20,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 400 || a.n != 2 || out != openAIRefusal {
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
	if code != 403 || a.n != 2 || out != vendor4x {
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
	fastPauses(t)
	retryRulesSet(t, 5, "", "502, 520-529")
	a := &scripted{replies: []reply{{502, "", busy502}, {200, "", chatOK}}}
	scriptedLone(t, a)
	if code, out := postAs(t, New(), "", hiChat); code != 502 || a.n != 1 || !strings.Contains(out, "upstream busy") {
		t.Errorf("a 502 to pass: %d after %d asks: %s", code, a.n, out)
	}

	fresh(t)
	fastPauses(t)
	retryRulesSet(t, -1, "", "502")
	a = &scripted{replies: []reply{{502, "", busy502}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	scriptedOn(t, "a", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	if err := provider.SaveGroup(provider.Group{Name: "G", Members: []string{"a/m", "b/m"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	if code, out := postAs(t, New(), "", `{"model":"group/g","messages":[{"role":"user","content":"hi"}]}`); code != 502 || a.n != 1 || b.n != 0 {
		t.Errorf("a group's 502 to pass: %d (a %d, b %d): %s", code, a.n, b.n, out)
	}
	restingUntil.Lock()
	for k := range restingUntil.note {
		t.Errorf("%s rests for a code passed on", k)
	}
	restingUntil.Unlock()
}

// A provider's own rules are over Settings'.
func TestProviderRetryRulesOverSettings(t *testing.T) {
	fresh(t)
	fastPauses(t)
	retryRulesSet(t, 5, "", "")
	one := 1
	a := &scripted{replies: []reply{{502, "", busy502}}}
	loneWith(t, a, func(p *provider.Provider) { p.RetryCount = &one })
	if code, _ := postAs(t, New(), "", hiChat); code != 502 || a.n != 2 {
		t.Errorf("the provider's count 1 under Settings' 5: %d after %d asks, want 2", code, a.n)
	}

	// Settings retry only 429s; the provider all of 500-599
	fresh(t)
	fastPauses(t)
	retryRulesSet(t, -1, "429", "")
	a = &scripted{replies: []reply{{502, "", busy502}, {200, "", chatOK}}}
	scriptedLone(t, a)
	if code, _ := postAs(t, New(), "", hiChat); code != 502 || a.n != 1 {
		t.Errorf("Settings' 429 only: a 502 answered %d after %d asks, want it not asked again", code, a.n)
	}
	fresh(t)
	fastPauses(t)
	retryRulesSet(t, -1, "429", "")
	a = &scripted{replies: []reply{{502, "", busy502}, {200, "", chatOK}}}
	loneWith(t, a, func(p *provider.Provider) { p.RetryCodes = "500-599" })
	if code, out := postAs(t, New(), "", hiChat); code != 200 || a.n != 2 {
		t.Errorf("the provider's 500-599 over Settings' 429: %d after %d asks: %s", code, a.n, out)
	}

	// and its pass codes over Settings' count
	fresh(t)
	fastPauses(t)
	retryRulesSet(t, 5, "", "")
	a = &scripted{replies: []reply{{503, "", busy502}}}
	loneWith(t, a, func(p *provider.Provider) { p.PassCodes = "503" })
	if code, _ := postAs(t, New(), "", hiChat); code != 503 || a.n != 1 {
		t.Errorf("the provider's 503 to pass: %d after %d asks", code, a.n)
	}
}

// While retries remain the agent sees none of the errors: only the last
// ask's comes back.
func TestOnlyTheLastErrorReachesTheAgent(t *testing.T) {
	fresh(t)
	fastPauses(t)
	retryRulesSet(t, 4, "", "")
	a := &scripted{replies: []reply{
		{500, "", `{"error":{"message":"first"}}`},
		{502, "", `{"error":{"message":"second"}}`},
		{503, "", `{"error":{"message":"third"}}`},
		{504, "", `{"error":{"message":"fourth"}}`},
		{500, "", `{"error":{"message":"fifth"}}`},
	}}
	scriptedLone(t, a)
	code, out := postAs(t, New(), "", hiChat)
	if code != 500 || a.n != 5 || !strings.Contains(out, "fifth") {
		t.Fatalf("%d after %d asks, want the fifth's 500: %s", code, a.n, out)
	}
	for _, w := range []string{"first", "second", "third", "fourth"} {
		if strings.Contains(out, w) {
			t.Errorf("the agent was told the %s error: %s", w, out)
		}
	}
}

// A code the user lists is asked again though magpie would hand it on;
// never a refusal of what the request says, nor of the account, and
// nobody rests for it.
func TestListedCodesAskAgainButNoRefusal(t *testing.T) {
	fresh(t)
	fastPauses(t)
	retryRulesSet(t, -1, "400, 401, 500-599", "")
	a := &scripted{replies: []reply{{400, "", vendor4x}, {200, "", chatOK}}}
	scriptedLone(t, a)
	if code, out := postAs(t, New(), "", hiChat); code != 200 || a.n != 2 {
		t.Errorf("a listed 400: %d after %d asks: %s", code, a.n, out)
	}

	for _, x := range []reply{
		{400, "", `{"error":{"code":"content_filter","message":"The response was filtered due to the prompt triggering content management policy"}}`},
		{400, "", `{"error":{"message":"This model's maximum context length is 128000 tokens. However, your messages resulted in 200000 tokens"}}`},
		{401, "", `{"error":{"message":"invalid api key"}}`},
	} {
		fresh(t)
		fastPauses(t)
		retryRulesSet(t, 5, "400, 401, 500-599", "")
		a := &scripted{replies: []reply{x, {200, "", chatOK}}}
		scriptedLone(t, a)
		if code, out := postAs(t, New(), "", hiChat); code == 200 || a.n != 1 {
			t.Errorf("%d %s asked again: %d after %d asks: %s", x.code, x.body, code, a.n, out)
		}
	}

	// in a group, the next member answers a listed 400, and the first
	// doesn't rest for it
	fresh(t)
	fastPauses(t)
	retryRulesSet(t, -1, "400", "")
	a = &scripted{replies: []reply{{400, "", vendor4x}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	scriptedOn(t, "a", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	if err := provider.SaveGroup(provider.Group{Name: "G", Members: []string{"a/m", "b/m"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	if code, out := postAs(t, New(), "", `{"model":"group/g","messages":[{"role":"user","content":"hi"}]}`); code != 200 || a.n != 1 || b.n != 1 {
		t.Errorf("a group's listed 400: %d (a %d, b %d): %s", code, a.n, b.n, out)
	}
	restingUntil.Lock()
	for k := range restingUntil.note {
		t.Errorf("%s rests for a listed 400", k)
	}
	restingUntil.Unlock()
}

// The count changes how often, never how fast: a 429 asked again past
// magpie's own waits no less than magpie's longest pause would, a
// Retry-After is waited, and one longer than magpie waits in place isn't
// asked again here.
func TestRetryCountKeepsMagpiesPauses(t *testing.T) {
	r := retryRules{count: 6}
	limited := readError([]byte(`{"error":{"message":"rate limit exceeded, please slow down"}}`))
	var prev time.Duration
	for again := range 6 {
		own := func(n int) (time.Duration, bool) { return limited.passing(429, http.Header{}, n) }
		wait, ok := r.asksAgain(429, http.Header{}, limited, again, own)
		if !ok {
			t.Fatalf("ask %d of a 429 not asked again under count 6", again)
		}
		if mw, mok := own(again); mok && wait < mw {
			t.Errorf("ask %d waits %s, MegaPie's own %s", again, wait, mw)
		}
		if wait < prev {
			t.Errorf("ask %d waits %s, shorter than the ask before's %s", again, wait, prev)
		}
		prev = wait
	}
	h := http.Header{"Retry-After": {"5"}}
	if wait, ok := r.asksAgain(429, h, limited, 4, func(n int) (time.Duration, bool) { return limited.passing(429, h, n) }); !ok || wait < 4*time.Second {
		t.Errorf("a 429's Retry-After of 5s past MegaPie's asks: %s %v", wait, ok)
	}
	h = http.Header{"Retry-After": {"60"}}
	busy := readError([]byte(busy502))
	if _, ok := r.asksAgain(503, h, busy, 0, func(n int) (time.Duration, bool) { return busy.passing(503, h, n) }); ok {
		t.Error("a minute's Retry-After asked again in place")
	}
	// a plan used up is no 429 to ask again, whatever the count
	spent := readError([]byte(`{"error":{"message":"You exceeded your current quota, please check your plan and billing details."}}`))
	if _, ok := r.asksAgain(429, http.Header{}, spent, 0, func(n int) (time.Duration, bool) { return spent.passing(429, http.Header{}, n) }); ok {
		t.Error("a used-up quota's 429 asked again")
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
			if w.Code != 200 || a.n != len(tc.replies) || !strings.Contains(out, "busy now") || strings.Contains(out, "partial") != tc.partial {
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
			if route.Status != 429 || len(route.Tries) != 1 || route.Tries[0].Status != 429 || route.Tries[0].Rest != nil {
				t.Errorf("expected one 429 with no rest, got %d with tries %+v", route.Status, route.Tries)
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
			if next.Code != 200 || !strings.Contains(next.Body.String(), "hello") || a.n != 3 {
				t.Fatalf("next request: got %d %s after %d sends total", next.Code, next.Body, a.n)
			}
		})
	}
}
