package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestRouteKeepsVendorFailure(t *testing.T) {
	fresh(t)
	qwen := candidate{p: provider.Provider{ID: "q", Preset: "qwen-token-plan", Chat: "https://token-plan.maas.qianwen.com/compatible-mode/v1"}, model: "m"}
	for _, tc := range []struct {
		name   string
		c      candidate
		status int
		body   string
		spent  bool
	}{
		{"Qwen concurrency", qwen, 429, qwenPlanBusyBodies[0], false},
		{"Qwen spent", qwen, 429, `{"error":{"message":"Monthly quota exceeded"}}`, true},
		{"Vercel 5 hours", vercelKey(), 429, vercelWindowRefusal, true},
		{"Vercel cycle", vercelKey(), 403, vercelSpentRefusal, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := readError([]byte(tc.body))
			why := text.failureOf(&tc.c, tc.status)
			if spent := why == failQuota || why == failCredit; spent != tc.spent {
				t.Fatalf("route classified %s, want spent=%v", why, tc.spent)
			}
			checkErrorOutput(t, tc.status, []byte(tc.body))
		})
	}
}
