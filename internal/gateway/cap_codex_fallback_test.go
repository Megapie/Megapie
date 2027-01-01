package gateway

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCappedLoneCodexAccountStopsAtTheCap(t *testing.T) {
	for _, stream := range []bool{true, false} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			codexSignedIn(t)
			b := newResetBackend(t)
			if err := provider.SetAccountCap("codex", "me@example.com", 80); err != nil {
				t.Fatal(err)
			}
			a := &scripted{replies: []reply{{200, "", chatSSEReply("OK")}, {200, "", chatSSEReply("OK")}}}
			scriptedOn(t, "a", provider.Chat, a)
			p, _ := provider.Find("codex")
			p.Fallback = []string{"a/m"}
			if err := provider.Save(*p); err != nil {
				t.Fatal(err)
			}
			post := func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(fmt.Sprintf(`{"model":"gpt-5.5","stream":%v,"input":"hi"}`, stream)))
				req.Header.Set("Authorization", "Bearer chatgpt-token")
				req.Header.Set("chatgpt-account-id", "acct-1")
				New().Handler().ServeHTTP(rec, req)
				return rec
			}
			capUsage(t, map[string]float64{"me@example.com": 85})
			rec := post()
			if tried, _ := b.seen(); rec.Code != 429 || !strings.Contains(rec.Body.String(), "usage cap reached") || tried != "" || a.n != 0 {
				t.Fatalf("past the cap: %d %s (codex %q, fallback %d)", rec.Code, rec.Body.String(), tried, a.n)
			}
			capUsage(t, map[string]float64{"me@example.com": 50})
			sticks.Lock()
			sticks.m = map[string]stick{}
			sticks.Unlock()
			rec = post()
			if tried, _ := b.seen(); rec.Code != 200 || tried != "acct-1" || a.n != 0 {
				t.Fatalf("under the cap: %d %s (codex %q, fallback %d)", rec.Code, rec.Body.String(), tried, a.n)
			}
		})
	}
}
