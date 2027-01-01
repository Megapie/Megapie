package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// googleRegion400 is Google's answer from a place it doesn't serve the API
// in, as Gemini, Code Assist and Antigravity send it.
const googleRegion400 = `{"error":{"code":400,"message":"User location is not supported for the API use.","status":"FAILED_PRECONDITION"}}`

// antigravityRegion400 is #1621's reproduction, the error as the agent was
// shown it.
const antigravityRegion400 = `{"error":{"message":"Antigravity: User location is not supported for the API use."}}`

// A refusal for where the request comes from is not about the request: it
// is retryable at 400, and the boundaries #1621 lists stay as they were.
func TestRegionRefusalIsRetryable(t *testing.T) {
	for _, x := range []struct {
		status int
		body   string
		want   bool
	}{
		{400, antigravityRegion400, true},
		{400, googleRegion400, true},
		{400, `{"error":{"message":"user location is NOT supported for the API use"}}`, true},
		{400, `{"error":{"code":"unsupported_country_region_territory","message":"Country, region, or territory not supported","type":"request_forbidden"}}`, true},
		{400, `{"error":{"message":"location field is not supported"}}`, false},
		{400, `{"error":{"message":"Invalid value for location parameter"}}`, false},
		{400, `{"error":{"message":"messages: field required"}}`, false},
		{200, antigravityRegion400, false},
	} {
		checkErrorOutput(t, x.status, []byte(x.body))
	}
}

// A conversation past the model's window that is refused for its region
// is told as the region refusal, not as a prompt too long to compact.
func TestRegionRefusalIsNotTooLong(t *testing.T) {
	for _, body := range []string{antigravityRegion400, googleRegion400, `{"error":{"message":"Invalid request parameters"}}`} {
		checkErrorOutput(t, 400, []byte(body))
	}
}

func TestGroupStopsAtARegionRefusal(t *testing.T) {
	for _, body := range []string{antigravityRegion400, googleRegion400} {
		fresh(t)
		a := &scripted{replies: []reply{{400, "", body}}}
		b := &scripted{replies: []reply{{200, "", chatOK}}}
		scriptedOn(t, "a", provider.Chat, a)
		scriptedOn(t, "b", provider.Chat, b)
		orderedTestGroup(t, "m", "a/m", "b/m")
		s := New()
		code, got := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
		if code != 400 || got != body || a.n != 1 || b.n != 0 {
			t.Fatalf("%d %s (a %d, b %d)", code, got, a.n, b.n)
		}
		r := s.trace.routes[len(s.trace.routes)-1]
		if len(r.Tries) != 1 || r.Tries[0].Status != 400 || r.Tries[0].Rest != nil {
			t.Fatalf("tries %+v", r.Tries)
		}
	}
}

func TestLegacyFallbackIgnoredOnRegionRefusal(t *testing.T) {
	plan := &fake{t: t, ctype: "application/json", code: 400, reply: antigravityRegion400}
	spare := &fake{t: t, ctype: "application/json", reply: `{"id":"from-spare","choices":[]}`}
	twoProviders(t, plan, spare)
	code, body := post(t, "/v1/chat/completions", chatReq)
	if code != 400 || body != plan.reply || plan.calls != 1 || spare.calls != 0 {
		t.Fatalf("%d %s", code, body)
	}
}
