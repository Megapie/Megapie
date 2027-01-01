package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func TestPassEveryOtherError(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		kind   string
	}{
		{"auth", 401, "invalid_api_key"}, {"access", 403, "permission_denied"},
		{"limit", 429, "rate_limit_exceeded"}, {"balance", 429, "insufficient_quota"},
		{"project", 429, "spend_limit_reached"}, {"org", 429, "organization_usage_limit_exceeded"},
		{"unscoped", 429, "usage_limit_reached"}, {"length", 400, "context_length_exceeded"},
		{"failed", 500, "server_error"}, {"busy", 503, "server_is_overloaded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			raw := `{"error":{"code":"` + tc.kind + `","message":"unavailable","param":"input","type":"` + tc.kind + `"}}`
			a := &scripted{replies: []reply{{tc.status, "application/json", raw}}, limited: http.Header{"Retry-After": {"17"}, "X-Request-Id": {"r-123"}}}
			b, c := &scripted{replies: []reply{{200, "", chatOK}}}, &scripted{replies: []reply{{200, "", chatOK}}}
			threeGroup(t, a, b, c)
			res := keysCall(New().Handler(), "POST", "/v1/chat/completions", fromHere, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
			if res.Code != tc.status || res.Body.String() != raw || a.n != 1 || b.n != 0 || c.n != 0 {
				t.Fatalf("upstream requests %d/%d/%d, got %d %s", a.n, b.n, c.n, res.Code, res.Body)
			}
			if tc.status == 429 && (res.Header().Get("Retry-After") != "17" || res.Header().Get("X-Request-Id") != "r-123") {
				t.Errorf("missing error headers: %s, %s", res.Header().Get("Retry-After"), res.Header().Get("X-Request-Id"))
			}
		})
	}
}

func TestResponsesDoesNotRetryWithoutCacheKey(t *testing.T) {
	fresh(t)
	raw := `{"error":{"code":"context_length_exceeded","message":"context length exceeded","type":"invalid_request_error"}}`
	a := &scripted{replies: []reply{{400, "application/json", raw}}}
	scriptedOn(t, "a", provider.Responses, a)
	r := keysCall(New().Handler(), "POST", "/v1/responses", fromHere, "", `{"model":"a/m","input":"hi","prompt_cache_key":"client"}`)
	if r.Code != 400 || r.Body.String() != raw || a.n != 1 {
		t.Errorf("upstream requests %d, got %d %s", a.n, r.Code, r.Body)
	}
}

func quotaAccounts(t *testing.T, says func(string, int) reply) *acctBackend {
	t.Helper()
	b := acctsSaying(t, says, "b@example.com", "c@example.com")
	typeCodexModels(t, "gpt-5.5")
	orderedTestGroup(t, "gpt-5.5", "codex/gpt-5.5")
	return b
}

func TestOnlyGroupAccountQuotaMoves(t *testing.T) {
	const project = `{"error":{"type":"usage_limit_reached","code":"spend_limit_reached","message":"Project budget","resets_in_seconds":7200}}`
	for _, tc := range []struct {
		name, model   string
		first, second reply
		want          string
		status        int
		text          string
	}{
		{"group", "auto/gpt-5.5", reply{429, "application/json", backendOut}, reply{503, "application/json", backend500}, "1 2", 503, "server_error"},
		{"twice", "auto/gpt-5.5", reply{429, "application/json", backendOut}, reply{429, "application/json", backendOut}, "1 2", 429, "usage_limit_reached"},
		{"direct", "gpt-5.5", reply{429, "application/json", backendOut}, reply{503, "application/json", backend500}, "1", 429, "usage_limit_reached"},
		{"shared", "auto/gpt-5.5", reply{429, "application/json", project}, reply{503, "application/json", backend500}, "1", 429, "spend_limit_reached"},
		{"rate", "auto/gpt-5.5", reply{429, "application/json", backendRate}, reply{503, "application/json", backend500}, "1", 429, "rate_limit_exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := quotaAccounts(t, func(acct string, n int) reply {
				if acct == "1" {
					return tc.first
				}
				return tc.second
			})
			r := turnAs(New(), true, tc.model)
			if got := b.got(); got != tc.want || r.Code != tc.status || !strings.Contains(r.Body.String(), tc.text) {
				t.Errorf("accounts %q, want %q, got %d %s", got, tc.want, r.Code, r.Body)
			}
		})
	}
}

func TestStopAtStreamFailure(t *testing.T) {
	fresh(t)
	wire := sse(`data: {"error":{"code":"insufficient_quota","type":"insufficient_quota","message":"Account quota exhausted"}}`)
	a := &scripted{replies: []reply{{200, "text/event-stream", wire}}}
	b, c := &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}, &scripted{replies: []reply{{200, "text/event-stream", chatFromB}}}
	threeGroup(t, a, b, c)
	res := keysCall(New().Handler(), "POST", "/v1/chat/completions", fromHere, "", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if a.n != 1 || b.n != 0 || c.n != 0 || strings.Count(res.Body.String(), "Account quota exhausted") != 1 {
		t.Errorf("upstream requests %d/%d/%d, got %d %s", a.n, b.n, c.n, res.Code, res.Body)
	}
}

func TestCodexRelayLeavesFailuresToClient(t *testing.T) {
	setup(t, provider.Chat, &fake{t: t})
	calls := 0
	const body = `{"error":{"type":"server_error","code":"server_is_overloaded","message":"The server is overloaded. Please try again later."}}`
	chatgpt(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(503)
		w.Write([]byte(body))
	})
	code, reply := codexPost(t, `{"model":"gpt-x","input":"hi"}`)
	if calls != 1 || code != 503 || reply != body {
		t.Fatalf("%d calls, status %d, reply %s", calls, code, reply)
	}
}

func TestOldFallbackDoesNotExtendPlan(t *testing.T) {
	fresh(t)
	scriptedOn(t, "fb", provider.Chat, &scripted{})
	var p provider.Provider
	if err := json.Unmarshal([]byte(`{"id":"up","key":"k","chat":"http://127.0.0.1:1/v1","models":["m"],"fallback":["fb/m"]}`), &p); err != nil {
		t.Fatal(err)
	}
	cs, _ := planFor(&p, "m", provider.Chat, planned{})
	if len(cs) != 1 || cs[0].p.ID != "up" {
		t.Fatalf("direct request planned on %v", placedIDs(cs))
	}
}

func TestGroupRemembersAccountWindow(t *testing.T) {
	for name, order := range map[string]string{"in order": provider.Ordered, "quota first": ""} {
		t.Run(name, func(t *testing.T) {
			b := quotaAccounts(t, func(acct string, n int) reply {
				if acct == "1" {
					return reply{429, "application/json", backendOut}
				}
				return reply{200, "text/event-stream", codexAnswer}
			})
			on := true
			if err := provider.ConfigureGroup(provider.AutoGroupID("gpt-5.5"), []string{"codex/gpt-5.5"}, &order, &on); err != nil {
				t.Fatal(err)
			}
			s := New()
			for i, want := range []string{"1 2", "2"} {
				r := turnAs(s, true, "auto/gpt-5.5")
				if got := b.got(); got != want || r.Code != 200 || strings.Count(r.Body.String(), "hello") != 1 || strings.Contains(r.Body.String(), "usage_limit_reached") {
					t.Fatalf("turn %d: accounts %q want %q, got %d %.420s", i, got, want, r.Code, r.Body)
				}
			}
		})
	}
}

func TestNeverSwitchBoundTurns(t *testing.T) {
	for name, field := range map[string]string{"previous": `"previous_response_id":"resp_123",`, "conversation": `"conversation":{"id":"conv_123"},`, "state": ""} {
		t.Run(name, func(t *testing.T) {
			b := quotaAccounts(t, func(string, int) reply { return reply{429, "application/json", backendOut} })
			body := codexKindBody("auto/gpt-5.5", "th-parent", "th-parent")
			req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader("{"+field+body[1:]))
			req.Header = codexKindHeaders("", "th-parent")
			if name == "state" {
				req.Header.Set("X-Codex-Turn-State", "already-bound")
			}
			r := httptest.NewRecorder()
			New().Handler().ServeHTTP(r, req)
			if name == "previous" {
				if got := b.got(); got != "" || r.Code != 400 || !strings.Contains(r.Body.String(), "previous_response_not_found") {
					t.Errorf("unresolved previous response: accounts %q status %d %s", got, r.Code, r.Body)
				}
				return
			}
			if got := b.got(); got != "1" || r.Code != 429 || !strings.Contains(r.Body.String(), "usage_limit_reached") {
				t.Errorf("accounts %q, got %d %.290s", got, r.Code, r.Body)
			}
		})
	}
}

func TestAmbiguousQuotaDoesNotSwitch(t *testing.T) {
	for name, body := range map[string]string{
		"scope on envelope":       `{"headers":{"x-ratelimit-scope":"organization"},"error":{"type":"usage_limit_reached","plan_type":"plus"}}`,
		"scope in error":          `{"error":{"type":"usage_limit_reached","plan_type":"plus","headers":{"RateLimit-Scope":"project"}}}`,
		"product in error":        `{"error":{"type":"usage_limit_reached","plan_type":"plus","headers":{"X-Codex-Active-Limit":"image-gen"}}}`,
		"shared plan on envelope": `{"plan_type":"business","error":{"type":"usage_limit_reached","plan_type":"plus"}}`,
		"rate on envelope":        `{"code":"rate_limit_exceeded","error":{"type":"usage_limit_reached","plan_type":"plus"}}`,
		"malformed":               backendOut + "junk",
		"team scoped":             `{"error":{"type":"usage_limit_reached","scope":"account","plan_type":"team"}}`,
		"chat choices":            `{"error":{"type":"usage_limit_reached","plan_type":"plus"},"choices":[{"message":{"content":"started"}}]}`,
		"messages content":        `{"error":{"type":"usage_limit_reached","plan_type":"plus"},"content":[{"type":"text","text":"started"}]}`,
		"gemini candidates":       `{"error":{"type":"usage_limit_reached","plan_type":"plus"},"candidates":[{"content":{"parts":[{"text":"started"}]}}]}`,
		"gemini usage":            `{"error":{"type":"usage_limit_reached","plan_type":"plus"},"usageMetadata":{"promptTokenCount":12}}`,
		"chat usage":              `{"error":{"type":"usage_limit_reached","plan_type":"plus"},"completion_tokens":3}`,
		"media data":              `{"error":{"type":"usage_limit_reached","plan_type":"plus"},"data":[{"url":"https://example.invalid/image"}]}`,
		"top-level billing":       `{"input_tokens":32,"error":{"type":"usage_limit_reached","plan_type":"plus"}}`,
		"partial text":            `{"error":{"type":"usage_limit_reached","plan_type":"plus"},"output_text":"partial"}`,
		"error plus stream":       `{"type":"response.failed","error":{"type":"usage_limit_reached","plan_type":"plus"}}`,
		"partial":                 backendOut[:len(backendOut)-1],
		"project":                 strings.Replace(backendOut, `"type"`, `"scope":"project","type"`, 1),
		"org":                     strings.Replace(backendOut, `"error"`, `"scope":"organization","error"`, 1),
		"shared":                  strings.Replace(backendOut, `"plus"`, `"team"`, 1),
		"billed":                  strings.Replace(backendOut, `"error"`, `"usage":{"input_tokens":2},"error"`, 1),
		"two errors":              `{"error":{"type":"usage_limit_reached","plan_type":"plus"},"error":{"type":"rate_limit_exceeded"}}`,
		"two types":               `{"error":{"type":"usage_limit_reached","type":"rate_limit_exceeded","plan_type":"plus"}}`,
		"two scopes":              `{"error":{"scope":"account","scope":"project","code":"account_quota_exhausted"}}`,
		"output":                  `{"error":{"type":"usage_limit_reached","plan_type":"pro","output":[{"type":"message"}]}}`,
		"conflict":                `{"error":{"scope":"account","type":"rate_limit_exceeded","code":"account_quota_exhausted"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			b := quotaAccounts(t, func(string, int) reply { return reply{429, "application/json", body} })
			r := turnAs(New(), true, "auto/gpt-5.5")
			if got := b.got(); got != "1" || r.Code != 429 || r.Body.String() != body {
				t.Errorf("accounts %q, got %d %.290s", got, r.Code, r.Body)
			}
		})
	}
}

func TestDirectAccountQuotaIsSentImmediately(t *testing.T) {
	w := httptest.NewRecorder()
	up := &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"7200"}, "X-Request-Id": {"quota-1"}}, Body: io.NopCloser(strings.NewReader(backendOut))}
	p := provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: "me@example.com"}}
	passError(newHoldWriter(w), p, provider.Responses, provider.Responses, up, &Usage{})
	if w.Code != 429 || w.Body.String() != backendOut || w.Header().Get("Retry-After") != "7200" || w.Header().Get("X-Request-Id") != "quota-1" {
		t.Errorf("expected immediate quota error, got %d %s %s", w.Code, w.Header(), w.Body)
	}
}

func checkErrorOutput(t *testing.T, status int, b []byte) http.Header {
	t.Helper()
	w := httptest.NewRecorder()
	h := newHoldWriter(w)
	h.checkQuota = true
	up := &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(bytes.NewReader(b)), Header: http.Header{"X-Request-Id": {"err-1"}}}
	p := provider.Provider{ID: "relay", Account: &provider.Account{Agent: "codex", User: "me@example.com"}}
	passError(h, p, provider.Responses, provider.Responses, up, &Usage{})
	if h.quota != nil || w.Code != status || !bytes.Equal(b, w.Body.Bytes()) || w.Header().Get("X-Request-Id") != "err-1" {
		t.Errorf("expected immediate %d %.160s, got %d %.160s", status, b, w.Code, w.Body.Bytes())
	}
	return w.Header()
}

func TestLongErrorIsStillACompleteResponse(t *testing.T) {
	fresh(t)
	raw := `{"error":{"message":"invalid input","detail":"` + strings.Repeat("x", 1<<20) + `","code":"context_length_exceeded"}}`
	a := &scripted{replies: []reply{{400, "application/json", raw}}}
	b, c := &scripted{replies: []reply{{200, "", chatOK}}}, &scripted{replies: []reply{{200, "", chatOK}}}
	threeGroup(t, a, b, c)
	res := keysCall(New().Handler(), "POST", "/v1/chat/completions", fromHere, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if res.Code != 400 || res.Body.String() != raw || a.n != 1 || b.n != 0 || c.n != 0 {
		t.Fatalf("%d/%d/%d requests, status %d length %d want %d", a.n, b.n, c.n, res.Code, res.Body.Len(), len(raw))
	}
}

func TestGroupSocketQuotaDuringContinuationDoesNotSwitch(t *testing.T) {
	b := quotaAccounts(t, func(acct string, n int) reply {
		if acct == "1" && n == 0 {
			return reply{200, "text/event-stream", codexAnswer}
		}
		return reply{429, "application/json", backendOut}
	})
	_, ts := sockServer(t)
	c, _, err := dialSock(t, ts, "/v1/responses", nil)
	if err != nil {
		t.Fatal(err)
	}
	send := func(prev, input string) string {
		return strings.Replace(create(prev, input), "fake/m1", "auto/gpt-5.5", 1)
	}
	first := last(c.turn(send("", userHi)))
	if first.Get("type").String() != "response.completed" || first.Get("response.id").String() == "" {
		t.Fatalf("start: %s", first.Raw)
	}
	end := last(c.turn(send(first.Get("response.id").String(), userMore)))
	if calls := b.got(); calls != "1 1" || end.Get("status").Int() != 429 || !strings.Contains(end.Raw, "usage_limit_reached") {
		t.Fatalf("accounts %q: %s", calls, end.Raw)
	}
}

func TestGroupSocketQuotaRequiresOnlyAnAccountError(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		want        int
	}{
		{"account", "", 2},
		{"billed", `"usage":{"input_tokens":12},`, 1},
		{"shared", `"scope":"project",`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			codexSignedIn(t, "spare@example.com")
			typeCodexModels(t, "gpt-5.5")
			orderedTestGroup(t, "gpt-5.5", "codex/gpt-5.5")
			socketOn(t)
			f := &fakeSocketBackend{frames: func(turn socketTurn) []string {
				if turn.header.Get("chatgpt-account-id") != "acct-1" {
					return wholeReply(turn)
				}
				return []string{`{"type":"error","status":429,"request_id":"q1","headers":{"Retry-After":"16","Set-Cookie":"private-cookie"},` + tc.extra + `"error":{"type":"usage_limit_reached","plan_type":"plus"}}`}
			}}
			up := httptest.NewServer(f)
			t.Cleanup(up.Close)
			was := provider.CodexBase
			provider.CodexBase = up.URL + "/backend-api/codex"
			t.Cleanup(func() { provider.CodexBase = was })

			r := turnAs(New(), true, "auto/gpt-5.5")
			posts, sockets := f.counts()
			if posts != 0 || sockets != tc.want || r.Header().Get("Set-Cookie") != "" || strings.Contains(r.Body.String(), "private-cookie") {
				t.Fatalf("posts=%d sockets=%d status=%d headers=%v body=%.260s", posts, sockets, r.Code, r.Header(), r.Body)
			}
			if tc.want == 1 {
				if r.Code != 429 || r.Header().Get("Retry-After") != "16" || !strings.Contains(r.Body.String(), "usage_limit_reached") {
					t.Fatalf("first error: %d %v %.260s", r.Code, r.Header(), r.Body)
				}
			} else if r.Code != 200 || r.Header().Get("Retry-After") != "" || !strings.Contains(r.Body.String(), "response.completed") {
				t.Fatalf("second result: %d %v %.260s", r.Code, r.Header(), r.Body)
			}
		})
	}
}

func TestGroupSocketFirstTurnCanSwitchOnce(t *testing.T) {
	b := quotaAccounts(t, func(acct string, n int) reply {
		if acct == "1" {
			return reply{429, "application/json", strings.Replace(backendOut, `,"resets_in_seconds":7200`, "", 1)}
		}
		return reply{200, "text/event-stream", codexAnswer}
	})
	_, ts := sockServer(t)
	c, _, err := dialSock(t, ts, "/v1/responses", nil)
	if err != nil {
		t.Fatal(err)
	}
	out := last(c.turn(strings.Replace(create("", userHi), "fake/m1", "auto/gpt-5.5", 1)))
	if calls := b.got(); calls != "1 2" || out.Get("type").String() != "response.completed" {
		t.Fatalf("accounts %q: %s", calls, out.Raw)
	}
	id := out.Get("response.id").String()
	if id == "" {
		t.Fatal("missing response id")
	}
	follow := last(c.turn(strings.Replace(create(id, userMore), "fake/m1", "auto/gpt-5.5", 1)))
	if calls := b.got(); calls != "2" || follow.Get("type").String() != "response.completed" {
		t.Fatalf("continuation used accounts %q, got %s", calls, follow.Raw)
	}

}

func TestGroupPreviousResponseStaysWithItsAccount(t *testing.T) {
	old := prevResponses
	prevResponses = newPrevStore(prevCap, prevTTL)
	t.Cleanup(func() { prevResponses = old })
	b := quotaAccounts(t, func(acct string, n int) reply {
		if acct == "1" {
			return reply{429, "application/json", strings.Replace(backendOut, `,"resets_in_seconds":7200`, "", 1)}
		}
		return reply{200, "text/event-stream", codexAnswer}
	})
	h := New().Handler()
	send := func(prev, input string) string {
		body := strings.Replace(create(prev, input), "fake/m1", "auto/gpt-5.5", 1)
		body = strings.Replace(body, `"store":false`, `"store":true`, 1)
		r := keysCall(h, "POST", "/v1/responses", fromHere, "", body)
		if r.Code != 200 {
			t.Fatalf("using %q: %d %s, accounts %q", prev, r.Code, r.Body, b.got())
		}
		for _, e := range events(r.Body.String()) {
			if e["type"] == "response.completed" {
				return e["response"].(map[string]any)["id"].(string)
			}
		}
		t.Fatalf("no completed response: %s", r.Body)
		return ""
	}
	id := send("", userHi)
	if calls := b.got(); calls != "1 2" || id == "" {
		t.Fatalf("first turn: accounts %q id %q", calls, id)
	}
	send(id, userMore)
	if calls := b.got(); calls != "2" {
		t.Errorf("follow-up used %q", calls)
	}
}

func TestQuotaChecksAllDeclaredScopes(t *testing.T) {
	for _, header := range []string{"X-RateLimit-Scope", "RateLimit-Scope"} {
		p := provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: "user@example.com"}}
		h := http.Header{}
		h.Add(header, "account")
		h.Add(header, "project")
		w := httptest.NewRecorder()
		held := newHoldWriter(w)
		held.checkQuota = true
		passError(held, p, provider.Responses, provider.Responses, &http.Response{StatusCode: 429, Header: h, Body: io.NopCloser(strings.NewReader(backendOut))}, &Usage{})
		if held.quota != nil {
			t.Errorf("%s: incompatible scopes triggered a switch", header)
		}
	}
}

func TestErrorReturnsOnlyClientHeaders(t *testing.T) {
	h := http.Header{}
	keep := []string{"X-Request-ID", "Request-ID", "Retry-After", "Retry-After-Ms", "X-Should-Retry", "X-RateLimit-Reset-Tokens", "RateLimit-Remaining", "X-Codex-Primary-Used-Percent", "X-Codex-Secondary-Reset-At"}
	drop := []string{"Set-Cookie", "Access-Control-Allow-Origin", "X-Magpie-Ratelimit", "Proxy-RateLimit", "X-Private-Ratelimit-Token", "X-Codex-Secret-Limit-Token", "X-Api-Key"}
	for _, k := range keep {
		h.Set(k, "15")
	}
	for _, k := range drop {
		h.Set(k, "secret")
	}
	w := httptest.NewRecorder()
	const raw = `{"error":{"message":"slow down","type":"rate_limit_exceeded"}}`
	passError(w, provider.Provider{}, provider.Responses, provider.Responses, &http.Response{StatusCode: 429, Header: h, Body: io.NopCloser(strings.NewReader(raw))}, &Usage{})
	if w.Code != 429 || w.Body.String() != raw {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, k := range keep {
		if w.Header().Get(k) != "15" {
			t.Errorf("missing %s", k)
		}
	}
	for _, k := range drop {
		if w.Header().Get(k) != "" {
			t.Errorf("sent %s", k)
		}
	}
}

func TestAccountGroupRequiresOptIn(t *testing.T) {
	for _, tc := range []struct {
		name   string
		spares []string
		want   bool
	}{
		{"only one", nil, false},
		{"same login", []string{"ME@example.com"}, false},
		{"separate", []string{"spare@example.com"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			codexSignedIn(t, tc.spares...)
			typeCodexModels(t, "gpt-5.5")
			found := false
			for _, g := range provider.Groups() {
				if g.ID == provider.AutoGroupID("gpt-5.5") {
					if !g.Disabled || len(g.Members) != 1 || g.Members[0] != "codex/gpt-5.5" {
						t.Fatalf("unexpected group: %+v", g)
					}
					found = true
				}
			}
			if found != tc.want {
				t.Fatalf("account group offered: %v, want %v", found, tc.want)
			}
		})
	}
}

func TestProductLimitCannotSpendAnotherAccountsQuota(t *testing.T) {
	p := provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: "a@example.com"}}
	for _, limit := range []string{"imagegen_premium", "image_gen", "other_product"} {
		h := make(http.Header)
		h.Set("X-Codex-Active-Limit", limit)
		rec := httptest.NewRecorder()
		held := newHoldWriter(rec)
		held.checkQuota = true
		passError(held, p, provider.Responses, provider.Responses, &http.Response{StatusCode: 429, Header: h, Body: io.NopCloser(strings.NewReader(backendOut))}, &Usage{})
		held.release()
		if held.quota != nil || rec.Code != 429 || rec.Body.String() != backendOut || rec.Header().Get("X-Codex-Active-Limit") != limit {
			t.Errorf("product %s changed account availability or error response: quota=%v status=%d body=%s", limit, held.quota, rec.Code, rec.Body)
		}
	}
}

func TestGroupRechecksAllowanceAfterQueue(t *testing.T) {
	for _, tc := range []struct {
		name, model string
		all         bool
		want        string
		status      int
	}{
		{"one spent", "auto/gpt-5.5", false, "2", 200},
		{"all spent", "auto/gpt-5.5", true, "", 429},
		{"direct", "codex/gpt-5.5", true, "1", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := quotaAccounts(t, func(string, int) reply { return reply{200, "text/event-stream", codexAnswer} })
			change(t, "codex", oneAtOnce)
			s := New()
			users := []string{"me@example.com", "b@example.com", "c@example.com"}
			var seats []seatRelease
			for _, user := range users {
				rel, _, err := s.lanes.take(t.Context(), "codex@"+user, 1, 0, 0, nil)
				if err != nil {
					t.Fatal(err)
				}
				seats = append(seats, rel)
			}
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- turnAs(s, true, tc.model) }()
			release := func() {
				for i := range seats {
					seats[i].discard()
				}
			}
			defer release()
			waitFor(t, "queue before dispatch", func() bool { return s.Lanes()["codex@me@example.com"].Waiting == 1 })
			for i, user := range users {
				if i != 0 && !tc.all {
					break
				}
				c := candidate{p: provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: user}}}
				c.rememberQuota(time.Now().Add(time.Hour))
			}
			release()
			select {
			case r := <-done:
				if got := b.got(); got != tc.want || r.Code != tc.status {
					t.Fatalf("accounts %q want %q: %d %s", got, tc.want, r.Code, r.Body)
				}
				if tc.status == 429 && (!strings.Contains(r.Body.String(), groupSpent) || r.Header().Get("Retry-After") != "3600" || len(lastRoute(s).Tries) != 0) {
					t.Fatalf("exhausted: %d %v %s", r.Code, r.Header(), r.Body)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("request remained queued")
			}
		})
	}
}

func checkReply(t *testing.T, status int, body string, want int, contains string) {
	t.Helper()
	if status != want || !strings.Contains(body, contains) {
		t.Fatalf("want %d containing %q, got %d %s", want, contains, status, body)
	}
}

func TestClientErrorHidesPrivateHeaders(t *testing.T) {
	const raw = `{"error":{"type":"overloaded","message":"later","headers":{"Authorization":"private-data","retry-after":"5"}},"headers":{"Set-Cookie":"private-data","X-Request-Id":"req-case"},"request_id":"req-preserved"}`
	const want = `{"error":{"type":"overloaded","message":"later","headers":{"retry-after":"5"}},"headers":{"X-Request-Id":"req-case"},"request_id":"req-preserved"}`
	w := httptest.NewRecorder()
	passError(w, provider.Provider{}, provider.Responses, provider.Responses, &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(raw))}, &Usage{})
	if w.Code != 503 || w.Body.String() != want {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
}

func TestSocketErrorDoesNotHideSharedQuota(t *testing.T) {
	p := provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: "user"}}
	frame := []byte(`{"type":"error","status":429,"headers":{"x-ratelimit-scope":"project"},"error":{"headers":{"x-ratelimit-scope":"account"},"type":"usage_limit_reached","plan_type":"plus"}}`)
	res := codexSocketError(httptest.NewRequest("POST", "/v1/responses", nil), http.Header{}, frame)
	w := httptest.NewRecorder()
	held := newHoldWriter(w)
	held.checkQuota = true
	passError(held, p, provider.Responses, provider.Responses, res, &Usage{})
	held.release()
	if held.quota != nil || w.Code != 429 || !strings.Contains(w.Body.String(), "usage_limit_reached") {
		t.Errorf("headers=%v quota=%v status=%d body=%s", res.Header, held.quota, w.Code, w.Body)
	}
}

func TestQuotaSwitchStaysWithinPlugin(t *testing.T) {
	member := func(user, service, key string) candidate {
		return candidate{p: provider.PluginAccountForTest(user, service, key), model: "m"}
	}
	first := member("first", "svc", "svc")
	others := []candidate{
		member("other", "another", "another"),
		member("renamed", "svc", "svc"),
		member("unknown", "svc", ""),
		member("spare", "svc", "svc#2"),
	}
	for i, c := range others[:3] {
		if got := quotaMate(&first, others[i:i+1], time.Now()); got != nil {
			t.Errorf("would send the same request to %s after an account quota refusal", c.p.ID)
		}
	}
	if got := quotaMate(&first, others, time.Now()); got == nil || got.p.ID != "spare" {
		t.Fatal("did not select the other account of the same plugin")
	}
}

func TestGroupQuotaKeepsSealedInputWithItsAccount(t *testing.T) {
	for name, item := range map[string]string{
		"escaped":    `{"type":"reasoning","id":"rs_123","encrypted\u005fcontent":"gAAAA-acct-1-r1","summary":[]}`,
		"reasoning":  `{"type":"reasoning","id":"rs_123","encrypted_content":"gAAAA-acct-1-r1","summary":[]}`,
		"compaction": `{"type":"compaction","id":"cmp_123","encrypted_content":"gAAAA-acct-1-c1"}`,
		"context":    `{"type":"context_compaction","id":"cc_123","encrypted_content":"gAAAA-acct-1-x1"}`,
		"search":     replayedTurn("acct-1", "1"),
	} {
		t.Run(name, func(t *testing.T) {
			b := quotaAccounts(t, func(string, int) reply { return reply{429, "application/json", backendOut} })
			body := strings.Replace(codexKindBody("auto/gpt-5.5", "th-parent", "th-parent"), userHi, item+","+userHi, 1)
			req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(body))
			req.Header = codexKindHeaders("", "th-parent")
			rec := httptest.NewRecorder()
			New().Handler().ServeHTTP(rec, req)
			if got := b.got(); got != "1" || rec.Code != 429 || !strings.Contains(rec.Body.String(), "usage_limit_reached") {
				t.Errorf("accounts %q, got %d %.290s", got, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestGroupMaySwitchWhenOnlyRequestingEncryptedOutput(t *testing.T) {
	b := quotaAccounts(t, func(_ string, _ int) reply { return reply{429, "application/json", backendOut} })
	body := codexKindBody("auto/gpt-5.5", "th-parent", "th-parent")
	body = strings.Replace(body, userHi, `{"type":"reasoning","summary":[],"encrypted_content":null},`+userHi, 1)
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(`{"include":["reasoning.encrypted_content"],`+body[1:]))
	req.Header = codexKindHeaders("", "th-parent")
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, req)
	checkReply(t, rec.Code, rec.Body.String(), 429, "usage_limit_reached")
	if got := b.got(); got != "1 2" {
		t.Errorf("accounts %q", got)
	}
}
