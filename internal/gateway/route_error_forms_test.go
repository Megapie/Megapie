package gateway

import (
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
)

func TestRouteVendorErrorForms(t *testing.T) {
	const denied = `{"code":"DataInspectionFailed","message":"Input text data may contain inappropriate content."}`
	for _, tc := range []struct {
		name       string
		status     int
		body, fail string
	}{
		{"JSON error", 400, denied, failRefused},
		{"SSE error", 400, "event:error\ndata: " + denied + "\n\n", failRefused},
		{"numeric code", 422, `{"error":{"type":"invalid_request_error","message":"input new_sensitive, content is sensitive, please check your input (1026)","code":1026}}`, failRefused},
		{"message code", 422, `{"error":{"type":"invalid_request_error","message":"input new_sensitive, image is sensitive, please check your input (1026)"}}`, failRefused},
		{"retirement", 410, `{"error":{"message":"demo/m has been retired. Use demo/chat-v2 instead.","code":"model_retired"}}`, ""},
		{"session rate", 429, `{"error":{"message":"New session request rate exceeded. Please retry later","type":"UserSessionLimitExceeded"}}`, failRate},
		{"regular rate", 429, `{"error":{"message":"Rate limit exceeded. Please retry later","type":"UserSessionLimitExceeded"}}`, failRate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			routes.Forget()
			kind := "application/json"
			if strings.HasPrefix(tc.body, "event:") {
				kind = "text/event-stream"
			}
			a := &scripted{replies: []reply{{tc.status, kind, tc.body}}}
			b := &scripted{replies: []reply{{200, "application/json", chatOK}}}
			scriptedOn(t, "a", provider.Chat, a)
			scriptedOn(t, "b", provider.Chat, b)
			orderedTestGroup(t, "m", "a/m", "b/m")
			s := New()
			status, out := postTo(t, s, "/v1/chat/completions", `{"model":"auto/m","messages":[{"role":"user","content":"hello"}]}`)
			tries := lastRoute(s).Tries
			if status != 200 || !strings.Contains(out, "hello") || len(tries) != 2 || a.n != 1 || b.n != 1 {
				t.Fatalf("got HTTP %d calls %d/%d, want one per member: %+v", status, a.n, b.n, tries)
			}
			first := tries[0]
			if tc.fail != "" && first.Fail != tc.fail {
				t.Errorf("failure %q, want %q", first.Fail, tc.fail)
			}
			if tc.fail == failRate && (first.Rest == nil || time.Until(first.Rest.Until) > time.Minute+time.Second) {
				t.Errorf("expected a short rate limit, got %+v", first.Rest)
			}
		})
	}
}

func TestVendorErrorBoundaries(t *testing.T) {
	if got := failure(429, []byte(`{"error":{"message":"Monthly request rate exceeded. Plan quota resets next month."}}`)); got != failQuota {
		t.Errorf("monthly quota read as %q", got)
	}
	if readError([]byte(`{"error":{"message":"Endpoint is gone","code":"endpoint_retired"}}`)).modelRetired(410) {
		t.Error("retired unrelated model")
	}
	for _, body := range []string{
		`{"error":{"message":"malformed request","code":1026}}`,
		"event: message\ndata: " + `{"code":"DataInspectionFailed","message":"echoed"}` + "\n\n",
		`{"error":{"message":"request payload: {\"code\":\"DataInspectionFailed\"}"}}`,
	} {
		if _, refused := policyRefusal([]byte(body)); refused {
			t.Errorf("misclassified %s", body)
		}
	}
}
