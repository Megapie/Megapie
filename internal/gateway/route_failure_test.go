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
			h := &holdWriter{p: tc.c.p, status: tc.status}
			h.held.WriteString(tc.body)
			result := rulesOf(tc.c.p).classify(h, &tc.c)
			if !result.retryable {
				t.Fatal("never offered to the next account")
			}
			if _, retry := result.retryInPlace(&tc.c, 0); tc.spent && (result.busy || retry) {
				t.Errorf("spent allowance considered temporary: busy=%t, retry=%t", result.busy, retry)
			}
			other, spent := keepFailure(nil, nil, &result, &Call{Status: tc.status, Error: tc.body})
			if (spent != nil) != tc.spent || (other != nil) == tc.spent {
				t.Fatalf("route classified %s but kept failure as spent=%v, want %v", result.reason, spent != nil, tc.spent)
			}
		})
	}
}
