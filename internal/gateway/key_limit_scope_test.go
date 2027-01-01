package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/gwbudget"
)

type spentTestLimit struct{ whole bool }

func (l spentTestLimit) Error() string            { return "limit spent" }
func (l spentTestLimit) RetryAfter(time.Time) int { return 60 }
func (l spentTestLimit) ResetAt() time.Time       { return time.Unix(1900000000, 0).UTC() }
func (l spentTestLimit) WholeKey() bool           { return l.whole }
func (l spentTestLimit) Held() bool               { return false }
func (l spentTestLimit) Reserve(access.Identity, int64, int64, string, time.Time) (func(), []access.SpentScope, gwbudget.Refusal) {
	return nil, nil, l
}
func (l spentTestLimit) Spent(access.Identity, time.Time) []access.SpentScope { return nil }

func TestKeyLimitSendsOnlyWholeKeyResetsToPeers(t *testing.T) {
	fresh(t)
	keys, secrets := newCaller(t, "limited")
	setLimit(t, keys[0].ID, &access.Limit{Period: "day", Tokens: 700})
	h := New().Handler()
	for _, whole := range []bool{false, true} {
		l := spentTestLimit{whole: whole}
		remove := gwbudget.Limit(l)
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(chatReq))
		r.Header.Set("Authorization", "Bearer "+secrets[0])
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		remove()
		if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" {
			t.Fatalf("refusal: %d %v", w.Code, w.Header())
		}
		want := ""
		if whole {
			want = l.ResetAt().Format(time.RFC3339)
		}
		if got := w.Header().Get(remoteKeyLimitHeader); got != want {
			t.Errorf("whole key %v: peer was told to hold the key until %q, want %q", whole, got, want)
		}
	}
}
