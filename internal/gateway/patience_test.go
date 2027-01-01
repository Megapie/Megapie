package gateway

import (
	"net/http"
	"testing"
)

func TestTransientRefusalDoesNotWaitOrReplan(t *testing.T) {
	for _, delay := range []string{"0", "1", "60", "3600"} {
		t.Run(delay, func(t *testing.T) {
			fresh(t)
			first := &scripted{replies: []reply{{429, "application/json", backendRate}, {200, "", chatOK}}, limited: http.Header{"Retry-After": {delay}}}
			second, third := &scripted{}, &scripted{}
			threeGroup(t, first, second, third)
			r := keysCall(New().Handler(), "POST", "/v1/chat/completions", fromHere, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
			if r.Code != 429 || r.Body.String() != backendRate || r.Header().Get("Retry-After") != delay || first.n != 1 || second.n != 0 || third.n != 0 {
				t.Fatalf("got %d %s, requests %d/%d/%d", r.Code, r.Body, first.n, second.n, third.n)
			}
		})
	}
}
