package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Volcengine Ark's refusals of an account's plan or money, as its error
// code table words them (docs.volcengine.com/docs/82379/1299023), in the
// envelope volcengine-go-sdk's arkruntime/model/error.go reads, with the
// request id Ark ends its messages with.
const (
	arkNoPlan = `{"error":{"code":"InvalidSubscription","message":"Your account (2100123456) does not have a valid coding plan subscription, or your subscription has expired. Request id: 021766112233445566778899aabbccddeeff00112233aabbccdd","param":"","type":"Forbidden"}}`
	arkOwes   = `{"error":{"code":"AccountOverdueError","message":"The request failed because your account has an overdue balance. Request ID: 021766112233445566778899aabbccddeeff00112233aabbccdd","param":"","type":"Forbidden"}}`
	arkOwesOp = `{"error":{"code":"OperationDenied.ServiceOverdue","message":"Operation is denied because your account balance is overdue. Request id: 021766112233445566778899aabbccddeeff00112233aabbccdd","param":"","type":"Forbidden"}}`
)

// Which refusals are read as an Ark account's plan or money: a key at
// any Ark endpoint (Coding Plan, Agent Plan, pay as you go, BytePlus), by
// the code or, retold without it, by the words; not the same body from
// another vendor, a relay in front of Ark, an account, nor a 5xx; and the
// refusals that are about the model or the request stay as they were.
func TestArkAccountOutScoped(t *testing.T) {
	ark := func(chat string) provider.Provider { return provider.Provider{ID: "volcengine", Key: "k", Chat: chat} }
	coding := ark("https://ark.cn-beijing.volces.com/api/coding/v3")
	agentPlan := ark("https://ark.cn-beijing.volces.com/api/plan/v3")
	payg := ark("https://ark.cn-beijing.volces.com/api/v3")
	byteplus := ark("https://ark.ap-southeast.bytepluses.com/api/v3")
	anthropicOnly := provider.Provider{ID: "volcengine", Key: "k", Anthropic: "https://ark.cn-beijing.volces.com/api/coding"}
	preset := provider.Provider{ID: "volc2", Key: "k", Preset: "volcengine", Chat: "http://127.0.0.1:9/api/coding/v3"}
	relay := provider.Provider{ID: "relay", Key: "k", Chat: "https://relay.example.com/v1"}
	openai := provider.Provider{ID: "openai", Key: "k", Chat: "https://api.openai.com/v1"}
	lookalike := provider.Provider{ID: "x", Key: "k", Chat: "https://ark.cn-beijing.volces.com.evil.example/v1"}
	account := provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: "me@example.com"}, Chat: "https://ark.cn-beijing.volces.com/api/v3"}
	retold := `{"type":"error","error":{"type":"invalid_request_error","message":"火山方舟: Your account (2100123456) does not have a valid coding plan subscription, or your subscription has expired."}}`
	notAccount := []string{
		`{"error":{"code":"InvalidParameter","message":"A parameter specified in the request is not valid: messages. Request id: 0217","param":"messages","type":"BadRequest"}}`,
		`{"error":{"code":"ModelNotOpen","message":"Your account 2100123456 has not activated the model doubao-seed-code. Please activate the model service in the Ark Console. Request id: 0217","param":"","type":"NotFound"}}`,
		`{"error":{"code":"SensitiveContentDetected","message":"The request failed because the input text may contain sensitive information. Request id: 0217","param":"","type":"BadRequest"}}`,
	}
	for _, c := range []struct {
		name   string
		p      provider.Provider
		status int
		body   string
		want   bool
	}{
		{"coding plan", coding, 400, arkNoPlan, true},
		{"coding plan 403", coding, 403, arkNoPlan, true},
		{"agent plan", agentPlan, 400, arkNoPlan, true},
		{"pay as you go", payg, 400, arkNoPlan, true},
		{"byteplus", byteplus, 400, arkNoPlan, true},
		{"anthropic endpoint", anthropicOnly, 400, arkNoPlan, true},
		{"preset at another host", preset, 400, arkNoPlan, true},
		{"retold without the code", coding, 400, retold, true},
		{"overdue", payg, 403, arkOwes, true},
		{"service overdue", payg, 403, arkOwesOp, true},
		{"5xx", coding, 502, arkNoPlan, false},
		{"relay", relay, 400, arkNoPlan, false},
		{"openai", openai, 400, arkNoPlan, false},
		{"look-alike host", lookalike, 400, arkNoPlan, false},
		{"account", account, 400, arkNoPlan, false},
		{"bad request", coding, 400, notAccount[0], false},
		{"model not open", coding, 404, notAccount[1], false},
		{"content", coding, 400, notAccount[2], false},
	} {
		text := readError([]byte(c.body))
		if got := c.p.AccountOverdue(c.status, text.words); got != c.want {
			t.Errorf("%s: AccountOverdue %v, want %v", c.name, got, c.want)
		}
		if c.want {
			if f := text.failureOf(&candidate{p: c.p}, c.status); f != failCredit {
				t.Errorf("%s: failureOf %q, want credit", c.name, f)
			}
			checkErrorOutput(t, c.status, text.body)
		}
	}
	// another vendor's same 400 is as before: the agent's, resting nobody
	for _, p := range []provider.Provider{relay, openai} {
		text := readError([]byte(arkNoPlan))
		checkErrorOutput(t, 400, []byte(arkNoPlan))
		if f := text.failureOf(&candidate{p: p}, 400); f != failure(400, []byte(arkNoPlan)) || f == failCredit {
			t.Errorf("%s: failureOf %q, want it unchanged", p.ID, f)
		}
	}
	// a refusal about the model or the request is the same on Ark as anywhere
	for _, b := range notAccount {
		text := readError([]byte(b))
		if f, g := text.failureOf(&candidate{p: coding}, 400), text.failureOf(&candidate{p: relay}, 400); f != g {
			t.Errorf("%.60s: %q on Ark, %q elsewhere", b, f, g)
		}
	}
}

func TestGroupReturnsExpiredPlanError(t *testing.T) {
	asks := []struct{ path, body string }{
		{"/v1/chat/completions", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"ping"}]}`},
		{"/v1/chat/completions", `{"model":"auto/m","messages":[{"role":"user","content":"ping"}]}`},
		{"/v1/messages", `{"model":"auto/m","max_tokens":50,"stream":true,"messages":[{"role":"user","content":"ping"}]}`},
		{"/v1/messages", `{"model":"auto/m","max_tokens":50,"messages":[{"role":"user","content":"ping"}]}`},
		{"/v1/responses", `{"model":"auto/m","stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}]}`},
		{"/v1/responses", `{"model":"auto/m","input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}]}`},
	}
	for _, isArk := range []bool{true, false} {
		for _, ask := range asks {
			name := map[bool]string{true: "ark", false: "relay"}[isArk] + ask.path + map[bool]string{true: "/stream", false: "/whole"}[strings.Contains(ask.body, `"stream":true`)]
			t.Run(name, func(t *testing.T) {
				fresh(t)
				var asked []string
				up := func(id string) string {
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						asked = append(asked, id)
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusBadRequest)
						io.WriteString(w, arkNoPlan)
					}))
					t.Cleanup(srv.Close)
					return srv.URL
				}
				a := provider.Provider{ID: "a", Name: "火山方舟", Key: "k-a", Models: []string{"m"}, Chat: up("a") + "/api/coding/v3"}
				if isArk {
					a.Preset = "volcengine"
				}
				b := provider.Provider{ID: "b", Name: "DeepSeek", Key: "k-b", Models: []string{"m"}, Chat: up("b") + "/v1"}
				for _, p := range []provider.Provider{a, b} {
					if err := provider.Save(p); err != nil {
						t.Fatal(err)
					}
				}
				orderedTestGroup(t, "m", "a/m", "b/m")
				s := New()
				for n := range 2 {
					asked = nil
					code, body := sendTo(s, ask.path, ask.body)
					if code != 400 || strings.Join(asked, ",") != "a" || !strings.Contains(body, "subscription") {
						t.Fatalf("request %d: %d %.400s (asked %v)", n+1, code, body, asked)
					}
				}
			})
		}
	}
}
