package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// zoecats on Discord (10-27): their LAN aggregator's 429, word for word.
const frequencyLimited = "Usage has exceeded the frequency limit. We will switch you to another model. Your usage limit for the original model will reset in 1 minutes."

// A 429 that says it is back within a wait a provider's patience can
// cover is a rate limit, waited for, whatever plan words it has besides;
// one that says it is back in hours, or that the money is spent, is not.
func TestShortResetIsARateLimit(t *testing.T) {
	for body, want := range map[string]string{
		`{"error":{"message":"` + frequencyLimited + `","type":"rate_limit_error"}}`: failRate,
		frequencyLimited: failRate,
		`{"error":{"message":"Usage limit exceeded, try again in 30 seconds"}}`: failRate,
		`{"error":{"message":"Daily usage limit hit. Retry after 20s."}}`:       failRate,
		`{"error":{"message":"用量超出频率限制，请 1 分钟后重试"}}`:                            failRate,
		`{"error":{"message":"额度已用完，30秒后再试"}}`:                                  failRate,
		`{"error":{"message":"Usage has exceeded the frequency limit."}}`:       failRate,
		// back in hours: the plan's, not waited
		`{"error":{"message":"Your usage limit for the original model will reset in 5 hours."}}`: failQuota,
		`{"error":{"message":"Your usage limit will reset in 0h 30min"}}`:                        failQuota,
		`{"error":{"message":"Daily free limit reached on model x. Try again in 23h 59m"}}`:      failQuota,
		`{"error":{"message":"You've hit your usage limit."}}`:                                   failQuota,
		// money spent, however soon it says to come back
		`{"error":{"message":"Insufficient balance. Please try again in 30 seconds"}}`:                        failCredit,
		`{"error":{"message":"余额不足，请充值后 1 分钟后重试"}}`:                                                           failCredit,
		`{"error":{"message":"You exceeded your current quota, please check your plan and billing details"}}`: failQuota,
	} {
		if got := failure(429, []byte(body)); got != want {
			t.Errorf("%s: %s, want %s", body, got, want)
		}
		checkErrorOutput(t, 429, []byte(body))
	}
	// a 403 saying the same isn't a rate limit
	if got := failure(403, []byte(frequencyLimited)); got == failRate {
		t.Errorf("403: %s", got)
	}
}

func TestLongRateLimitIsClientDecision(t *testing.T) {
	checkErrorOutput(t, 429, []byte(`{"error":{"message":"`+frequencyLimited+`"}}`))
}

func checkRateLimit(t *testing.T, body string) {
	t.Helper()
	u := &busyUpstream{replies: []busyReply{{code: 429, body: body}, {code: 200, body: anthropicAnswer}}}
	s := busyProvider(t, u)
	rec := keysCall(s.Handler(), "POST", "/v1/messages", fromHere, "", singleAsk(true))
	if rec.Code != 429 || rec.Body.String() != body || u.asked() != 1 {
		t.Fatalf("agent got %d %q, upstream asked %d times", rec.Code, rec.Body, u.asked())
	}
	if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Fail != failRate || r.Tries[0].Again != 0 || r.Tries[0].Rest != nil {
		t.Fatalf("rate limit must go directly to the client: %+v", r.Tries)
	}
}
func TestClientOwnsFrequencyLimitWait(t *testing.T) {
	said := strings.Replace(frequencyLimited, "reset in 1 minutes", "reset in 2 seconds", 1)
	checkRateLimit(t, `{"type":"error","error":{"type":"rate_limit_error","message":"`+said+`"}}`)
}

// The #7274 reporter's 429 from OpenAI, the body as it came with only the
// organization redacted: a tokens-per-minute limit whose closing advice,
// "adding a payment method … /account/billing", the credit words match.
const tpmWithPaymentAdvice = `{
  "message": "Rate limit reached for gpt-6.2-sol in organization <redacted> on tokens per min (TPM): Limit 1000000, Used 736214, Requested 401420. Please try again in 8.259s. Visit https://platform.openai.com/account/rate-limits to learn more. You can increase your rate limit by adding a payment method to your account at https://platform.openai.com/account/billing.",
  "type": "tokens",
  "param": null,
  "code": "rate_limit_exceeded"
}`

func TestRateLimitWithBillingAdviceIsStillRateLimited(t *testing.T) {
	body := []byte(tpmWithPaymentAdvice)
	if got := failure(429, body); got != failRate {
		t.Fatalf("failure %s, want %s", got, failRate)
	}
	checkErrorOutput(t, 429, body)
	for _, b := range []string{
		`{"error":{"code":"credit_balance_exhausted","message":"Credits exhausted. Requested 40000 above your TPM limit."}}`,
		`{"error":{"message":"Insufficient balance. Please try again in 30 seconds"}}`,
		`{"error":{"message":"Rate limit reached. Please add a payment method to continue."}}`,
		`{"error":{"message":"Too many requests: your account is suspended for billing."}}`,
	} {
		checkErrorOutput(t, 429, []byte(b))
	}
}

func TestClientOwnsTPMWithBillingAdvice(t *testing.T) {
	checkRateLimit(t, tpmWithPaymentAdvice)
}

// #10845: SenseTime Raccoon's 429 [200113] "短时间内使用量较高，请稍后再试"
// contains the substring "用量" inside "使用量", which plannedWords and
// usedUpWords misclassified as failQuota — skipping the same-account 429
// retry and resting the account 15 minutes instead of a rate limit's minute.
const raccoonShortBurst429 = `{"code":200113,"message":"商汤小浣熊: 短时间内使用量较高，请稍后再试 [200113] (HTTP 429)","type":"rate_limit_error"}`

func TestShortBurstUsageIsRateLimit(t *testing.T) {
	for body, want := range map[string]string{
		raccoonShortBurst429: failRate,
		`{"code":200113,"message":"短时间内使用量较高，请稍后再试"}`:                       failRate,
		`{"error":{"message":"短时间用量过高，请稍后重试"}}`:                             failRate,
		`{"error":{"message":"短时间内使用量较高，您的每日额度已用完"}}`:                       failQuota,
		`{"error":{"message":"短时间内使用量较高，将在 2026-12-20 18:00:00 UTC+8 重置"}}`: failQuota,
		`{"error":{"message":"短时间内使用量较高，积分余额不足，请充值"}}`:                      failCredit,
	} {
		if got := failure(429, []byte(body)); got != want {
			t.Errorf("%s: failure = %s, want %s", body, got, want)
		}
		checkErrorOutput(t, 429, []byte(body))
	}
	// a 403 saying the same is not a 429 rate limit
	if got := failure(403, []byte(raccoonShortBurst429)); got == failRate {
		t.Errorf("403: failure = %s, want non-rate", got)
	}
	// rests as a rate limit (~1m), not a 15m quota rest

}

func TestShortBurst429GoesToClient(t *testing.T) {
	checkRateLimit(t, raccoonShortBurst429)
	fresh(t)
	var asked []string
	poolUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k := r.Header.Get("Authorization")
		asked = append(asked, k)
		if k == "Bearer k1" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(429)
			w.Write([]byte(raccoonShortBurst429))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":"ok","choices":[{"message":{"role":"assistant","content":"hi"}}]}`))
	}))
	t.Cleanup(poolUp.Close)
	if err := provider.Save(provider.Provider{
		ID: "rac", Name: "Raccoon", Chat: poolUp.URL, Key: "k1",
		Keys:   []provider.KeyAccount{{Key: "k2", Name: "acct2"}},
		Models: []string{"m"},
	}); err != nil {
		t.Fatal(err)
	}
	s2 := New()
	code, body := postAs(t, s2, "", `{"model":"rac/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 429 || body != raccoonShortBurst429 || len(asked) != 1 || asked[0] != "Bearer k1" {
		t.Fatalf("code %d body %s asked %v", code, body, asked)
	}
	r2 := lastRoute(s2)
	if len(r2.Tries) != 1 || r2.Tries[0].Fail != failRate || r2.Tries[0].Rest != nil || r2.Tries[0].Again != 0 {
		t.Fatalf("rate limit on the first key: %+v", r2.Tries)
	}
}
