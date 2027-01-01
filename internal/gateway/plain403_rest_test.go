package gateway

import (
	"io"
	"net/http"
	"slices"

	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func checkNoAccountPenalty(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if r, ok := restOf(key); ok {
			t.Errorf("%s resting: %+v", key, r)
		}

	}
}

func TestPlain403StaysOnSelectedAccount(t *testing.T) {
	forbid := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"error":{"message":"Forbidden"}}`)
	}
	for _, x := range []struct {
		name   string
		spares []string
		also   []string // accounts after acct-1 that refuse too
	}{
		{"one spare", []string{"b@example.com"}, nil},
		{"second would refuse before third", []string{"b@example.com", "c@example.com"}, []string{"acct-2"}},
		{"all would refuse", []string{"b@example.com"}, []string{"acct-2"}},
	} {
		t.Run(x.name, func(t *testing.T) {
			codexSignedIn(t, x.spares...)
			if err := provider.SetRouting("codex", provider.Ordered); err != nil {
				t.Fatal(err)
			}
			var tried []string
			chatgptRefusing(t, &tried, forbid, x.also...)
			s := New()
			code, body := codexAskOn(s, `{"model":"gpt-5.5","stream":true,"input":"ping"}`)
			checkReply(t, code, body, 403, "Forbidden")
			r := lastRoute(s)
			if !slices.Equal(tried, []string{"acct-1"}) || len(r.Tries) != 1 || r.Tries[0].Rest != nil || r.Tries[0].Status != 403 {
				t.Fatalf("tried %v: %+v", tried, r.Tries)
			}
			for _, user := range append([]string{"me@example.com"}, x.spares...) {
				checkNoAccountPenalty(t, "codex@"+user)
			}
		})
	}
}
