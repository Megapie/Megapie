package gateway

import (
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
)

// pointsSpent are refusals of an account whose 积分 (points) are used up,
// under the request-error statuses vendors pick for it. FarSignalX on X
// said only "积分已经用完"; the JSON around these words, an OpenAI-style
// gateway's error shapes, is not a captured reply.
var pointsSpentReplies = []struct {
	status int
	body   string
}{
	{400, `{"error":{"message":"积分已经用完","type":"invalid_request_error"}}`},
	{400, `{"error":{"message":"当前积分不足，无法调用该模型","type":"invalid_request_error"}}`},
	{400, `{"code":40001,"msg":"积分不足"}`},
	{422, `{"error":{"message":"您的剩余积分为 0。"}}`},
	{403, `{"error":{"message":"积分不足"}}`},
	{429, `{"error":{"message":"您的积分已用完","type":"rate_limit"}}`},
}

// An account's 积分 used up is the account out of credit, whatever the
// status: another member may have points left, so the request goes on to
// it, and the spent one rests as out of credit. Under a 400 or a 422 it
// read as the request's own fault, so the request ended there and nothing
// rested. A rate limit in Chinese, and a request's own fault that says
// 点数, are as they were.
func TestPointsUsedUpIsOutOfCredit(t *testing.T) {
	for _, r := range pointsSpentReplies {
		b := []byte(r.body)
		if got := failure(r.status, b); got != failCredit {
			t.Errorf("%d %s: %s, want %s", r.status, r.body, got, failCredit)
		}
		checkErrorOutput(t, r.status, b)
	}
	for _, r := range []struct {
		status int
		body   string
		want   string
	}{
		{429, `{"error":{"message":"请求频率过高，请稍后再试"}}`, failRate},
		{429, `{"error":{"message":"Too many requests: rate limit points exhausted, retry in 10s"}}`, failRate},
		{400, `{"error":{"message":"采样点数不足","type":"invalid_request_error"}}`, failOther},
		{400, `{"error":{"message":"本模型积分为0.5倍","type":"invalid_request_error"}}`, failOther},
	} {
		if got := failure(r.status, []byte(r.body)); got != r.want {
			t.Errorf("%d %s: %s, want %s", r.status, r.body, got, r.want)
		}
	}
	checkErrorOutput(t, 400, []byte(`{"error":{"message":"采样点数不足","type":"invalid_request_error"}}`))
}

func TestGroupPointsMessageCannotChangeAccounts(t *testing.T) {
	for _, routing := range []string{"", provider.Ordered, provider.Rotate} {
		t.Run("routing="+routing, func(t *testing.T) {
			fresh(t)
			routes.Forget(provider.GroupPrefix + "auto-m")
			t.Cleanup(func() { routes.Forget(provider.GroupPrefix + "auto-m") })
			var spentAsked, okAsked atomic.Int32
			serveOn(t, "spent", "sk-spent", []string{"m"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				spentAsked.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, `{"error":{"message":"积分已经用完","type":"invalid_request_error"}}`)
			}))
			serveOn(t, "healthy", "sk-healthy", []string{"m"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				okAsked.Add(1)
				time.Sleep(20 * time.Millisecond)
				streamed(w, r)
			}))
			on := true
			if err := provider.ConfigureGroup("auto-m", []string{"spent/m", "healthy/m"}, &routing, &on); err != nil {
				t.Fatal(err)
			}
			s := New()
			const n = 4
			for i := 0; i < n; i++ {
				beforeSpent, beforeOK := spentAsked.Load(), okAsked.Load()
				code, body := postAs(t, s, "", fmt.Sprintf(`{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"q %d"}]}`, i))
				spent, good := spentAsked.Load()-beforeSpent, okAsked.Load()-beforeOK
				if spent+good != 1 || len(lastRoute(s).Tries) != 1 {
					t.Fatalf("request %d made %d/%d calls", i, spent, good)
				}
				if spent == 1 {
					checkReply(t, code, body, 400, "积分已经用完")
				} else {
					checkReply(t, code, body, 200, "[DONE]")
				}
				checkNoAccountPenalty(t, "spent", "spent/m")
			}
			if spentAsked.Load() == 0 || routing == provider.Ordered && spentAsked.Load() != n || routing == provider.Rotate && spentAsked.Load() != n/2 {
				t.Errorf("spent=%d healthy=%d", spentAsked.Load(), okAsked.Load())
			}
		})
	}
}
