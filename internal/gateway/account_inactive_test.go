package gateway

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

const (
	// inactiveBody and wafPage are what #10532's reporter was answered,
	// byte for byte and by the page's parts.
	inactiveBody = `{"error":{"code":"account_inactive","message":"account is not active","param":null,"type":"permission_error"}}`
	wafPage      = `405 <!doctypehtml><html lang="zh-cn"><head><meta charset="utf-8"><title>405</title></head><body><div data-spm="a3c0e"><script>var renderData = {"traceid":"0a0205ce17974925053943663e0072","lang":"cn"};</script><a href="https://errors.aliyun.com/error"></a><div id="block_message">_waf_</div></div></body></html>`
	outOfMoney   = `402 {"error":{"message":"insufficient balance","type":"insufficient_quota","code":"insufficient_balance"}}`
)

func TestInactiveAccountDoesNotSwitch(t *testing.T) {
	f := pluginGroup(t, "bonus", 7, false)
	s := New()
	for _, tt := range []struct {
		body   string
		status int
	}{{wafPage, 405}, {inactiveBody, 403}, {outOfMoney, 402}} {
		f.says(func(string, string) string { return tt.body })
		got, _ := f.turns(t, s, "conv-1", 2, tt.status)
		wantAsked(t, "inactive account", got, "k1", "k1")
		if rs := RestsUnder(f.pid + "@"); len(rs) != 0 {
			t.Fatalf("unexpected rests: %+v", rs)
		}
	}
}

func TestInactiveAccountInEveryProtocol(t *testing.T) {
	f := pluginGroup(t, "bonus", 3, false)
	for _, a := range []struct{ path, body string }{
		{"/v1/messages", `{"model":"auto/grok-4.7","max_tokens":10,"stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/messages", `{"model":"auto/grok-4.7","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/responses", `{"model":"auto/grok-4.7","stream":true,"input":"hi"}`},
		{"/v1/chat/completions", `{"model":"auto/grok-4.7","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
	} {
		for name, said := range map[string]string{
			"both":     inactiveBody,
			"code":     `{"error":{"code":"account_inactive","message":"Contact support."}}`,
			"sentence": `{"error":{"message":"Account is not active.","type":"permission_error"}}`,
		} {
			f.again()
			f.says(func(key, _ string) string {
				if key != "k3" {
					return said
				}
				return ""
			})
			s := New()
			for i, want := range []string{"k1", "k1"} {
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", a.path, strings.NewReader(a.body)))
				if got := f.since(); rec.Code != 403 || got != want {
					t.Errorf("%s %s, request %d: %d, asked %q, want %q; tries %+v", a.path, name, i+1, rec.Code, got, want, lastRoute(s).Tries)
				}
			}
			for _, k := range []string{"k1", "k2"} {
				if r, ok := grokRest(t, f, k); ok {
					t.Errorf("%s %s: %s rests %v %+v", a.path, name, k, ok, r)
				}
			}
		}
	}
}

func TestOnlyTheAccountIsInactive(t *testing.T) {
	c := candidate{p: provider.Provider{ID: "bonus", Name: "Bonus"}, model: "m"}
	said := func(code, message string) string {
		return fmt.Sprintf(`{"error":{"code":%q,"message":%q,"type":"permission_error"}}`, code, message)
	}
	for _, x := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"the reporter's", 403, inactiveBody, failRestricted},
		{"at the top level", 403, `{"code":"ACCOUNT_INACTIVE","message":"no"}`, failRestricted},
		{"told by MegaPie", 403, `{"type":"error","error":{"type":"permission_error","message":"Bonus: account is not active (HTTP 403, account_inactive)"}}`, failRestricted},
		{"told by MegaPie, code alone", 403, `{"type":"error","error":{"type":"permission_error","message":"Bonus: Contact support. (HTTP 403, account_inactive, request id r1)"}}`, failRestricted},

		{"a model", 403, said("model_inactive", "model m is not active"), failOther},
		{"a key", 403, said("api_key_inactive", "API key is not active"), failOther},
		{"a project", 403, said("project_inactive", "project p is not active"), failOther},
		{"a service account", 403, said("forbidden", "service account is not active"), failOther},
		{"a longer sentence", 403, said("forbidden", "account is not active for model m"), failOther},
		{"the code in its words", 403, said("forbidden", `the tool said {"code":"account_inactive"}`), failOther},
		{"an account inactive in another field", 403, `{"error":{"message":"Forbidden","param":"account_inactive"}}`, failOther},
		{"Factory's, plugins#243", 403, `{"error":{"message":"Forbidden"}}`, failOther},
		{"OpenAI's billing", 403, said("billing_not_active", "Your account is not active, please check your billing details on our website."), ""},
		{"its credit", 403, said("account_inactive", "insufficient balance"), failCredit},
		{"its quota", 403, said("account_inactive", "You've hit your usage limit"), failQuota},
		{"its rate", 429, said("account_inactive", "Too many requests"), failRate},
		{"a server's fault", 500, inactiveBody, failOther},
	} {
		text := readError([]byte(x.body))
		got := text.failureOf(&c, x.status)
		if x.want == "" && got == failRestricted || x.want != "" && got != x.want {
			t.Errorf("%s: reads as %q, want %q", x.name, got, x.want)
		}
		checkErrorOutput(t, x.status, []byte(x.body))
	}
}
