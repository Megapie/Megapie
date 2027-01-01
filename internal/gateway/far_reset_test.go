package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

func TestEveryAccountCappedEndsCodexTurn(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	b := newResetBackend(t)
	capUsage(t, map[string]float64{"me@example.com": 75, "spare@example.com": 92})
	for user, cap := range map[string]float64{"me@example.com": 70, "spare@example.com": 90} {
		if err := provider.SetAccountCap("codex", user, cap); err != nil {
			t.Fatal(err)
		}
	}
	srv := New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(`{"model":"gpt-5.5","stream":true,"input":"ping"}`))
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	req.Header.Set("chatgpt-account-id", "acct-1")
	srv.Handler().ServeHTTP(rec, req)
	if tried, _ := b.seen(); rec.Code != 429 || tried != "" {
		t.Fatalf("%d tried %q: %s", rec.Code, tried, rec.Body)
	}
	if gjson.Get(rec.Body.String(), "error.type").String() != "rate_limit_error" || rec.Header().Get("X-Should-Retry") != "" {
		t.Fatalf("local cap misrepresented as the upstream plan: %s", rec.Body)
	}
	if ra, _ := strconv.Atoi(rec.Header().Get("Retry-After")); ra < 2*3600 {
		t.Errorf("Retry-After %q, want the window's reset kept", rec.Header().Get("Retry-After"))
	}
	if msg := gjson.Get(rec.Body.String(), "error.message").String(); !strings.Contains(msg, "past its 70% cap") {
		t.Errorf("MegaPie's words are gone from the message: %q", msg)
	}
	if calls := srv.Recent(); len(calls) == 0 || calls[0].Status != 429 || calls[0].Error != "every account at its usage cap" {
		t.Fatalf("request log %+v", calls)
	}
}

func TestFarResetEndsCodexSocketTurn(t *testing.T) {
	fresh(t)
	u := &respUp{}
	u.reply = func(w http.ResponseWriter, r *http.Request, n int) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "221106")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"type":"rate_limit_error","message":"weekly quota used up"}}`)
	}
	sockUp(t, u)
	_, ts := sockServer(t)
	c, _, err := dialSock(t, ts, "/v1/responses", nil)
	if err != nil {
		t.Fatal(err)
	}
	e := last(c.turn(create("", userHi)))
	if e.Get("type").String() != "error" || e.Get("status").Int() != 429 {
		t.Fatalf("%v", e)
	}
	if e.Get("error.type").String() != "rate_limit_error" || e.Get("error.message").String() != "weekly quota used up" || e.Get("headers.retry-after").String() != "221106" || e.Get("error.resets_at").Exists() {
		t.Fatalf("socket changed the upstream error: %s", e.Raw)
	}
}
