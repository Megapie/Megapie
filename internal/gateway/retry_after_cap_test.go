package gateway

import (
	"github.com/yetone/magpie/internal/provider"
	"net/http"
	"strings"
	"testing"
)

func capRetryAfterOn(t *testing.T, secs int) {
	t.Helper()
	legacyOptions(t, map[string]any{"retryAfterCap": secs})
}

func TestLongWaitReachesClientUnchanged(t *testing.T) {
	for _, body := range []string{
		`{"error":{"type":"usage_limit_reached","plan_type":"plus","message":"Out of quota","resets_at":1900000000}}`,
		`{"error":{"code":"rate_limit_exceeded","message":"` + strings.Repeat("x", 128<<10) + `"}}`,
	} {
		t.Run(body[:20], func(t *testing.T) {
			fresh(t)
			capRetryAfterOn(t, 2)
			a := &scripted{replies: []reply{{429, "application/json", body}}, limited: http.Header{"Retry-After": {"20000"}, "Retry-After-Ms": {"19999500"}, "X-Codex-Primary-Used-Percent": {"100"}}}
			scriptedOn(t, "a", provider.Responses, a)
			r := keysCall(New().Handler(), "POST", "/v1/responses", fromHere, "", `{"model":"a/m","input":"hi"}`)
			if a.n != 1 || r.Code != 429 || r.Body.String() != body || r.Header().Get("Retry-After") != "20000" || r.Header().Get("Retry-After-Ms") != "19999500" || r.Header().Get("X-Codex-Primary-Used-Percent") != "100" || r.Header().Get("X-Should-Retry") != "" {
				t.Fatalf("%d requests, got %d %v, %d bytes", a.n, r.Code, r.Header(), r.Body.Len())
			}
		})
	}
}
