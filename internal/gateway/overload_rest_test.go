package gateway

import (
	"io"
	"net/http"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// What celestial_eagle_99230's request log had from the ChatGPT backend on
// /backend-api/codex/responses (Discord, v0.1.2670, eight Plus accounts on
// gpt-6-sol): a 529 whose error is the server's overload.
const chatgptOverloaded = `{"error":{"type":"service_unavailable_error","code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}`

func TestOverloadRestsNoAccount(t *testing.T) {
	codexSignedIn(t, "b@example.com", "c@example.com")
	if err := provider.SetRouting("codex", provider.Ordered); err != nil {
		t.Fatal(err)
	}
	var tried []string
	chatgptRefusing(t, &tried, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(529)
		io.WriteString(w, chatgptOverloaded)
	}, "acct-2")
	s := New()
	for turn := 1; turn <= 6; turn++ {
		code, out := codexAskOn(s, `{"model":"gpt-6-sol","stream":true,"input":"ping"}`)
		if code != 529 || out != chatgptOverloaded || len(tried) != turn || tried[turn-1] != "acct-1" {
			t.Fatalf("turn %d: %d %s, accounts %v", turn, code, out, tried)
		}
		r := lastRoute(s)
		if len(r.Tries) != 1 || r.Tries[0].Rest != nil {
			t.Fatalf("tries: %+v", r.Tries)
		}
		for _, who := range []string{"codex@me@example.com", "codex@b@example.com", "codex@c@example.com"} {
			checkNoAccountPenalty(t, who, who+"/gpt-6-sol")
		}
	}
}
