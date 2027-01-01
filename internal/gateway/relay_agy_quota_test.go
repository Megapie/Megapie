package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestRelayAgyQuotaLeavesTheOtherModelAvailable(t *testing.T) {
	fresh(t)
	const opus, gemini = "claude-opus-4-6", "gemini-3-pro"
	const said = "agy bridge: Antigravity quota reached: Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 115h0m0s. (out of its allowance: not asked again before 18:20)"
	var mu sync.Mutex
	asked := map[string]int{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Model string `json:"model"`
		}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &q)
		mu.Lock()
		asked[q.Model]++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if q.Model == opus {
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"`+said+`","type":"rate_limit_error"}}`)
			return
		}
		io.WriteString(w, chatOK)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: up.URL + "/v1", Models: []string{opus, gemini}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	if code, body := postAs(t, s, "", `{"model":"relay/`+opus+`","messages":[{"role":"user","content":"hi"}]}`); code != http.StatusTooManyRequests {
		t.Fatalf("Opus answered %d %s", code, body)
	}
	if r, ok := restOf("relay"); ok {
		t.Fatalf("the whole key rests: %+v", r)
	}
	checkNoAccountPenalty(t, "relay/"+opus)
	code, body := postAs(t, s, "", `{"model":"relay/`+gemini+`","messages":[{"role":"user","content":"hi"}]}`)
	mu.Lock()
	defer mu.Unlock()
	if code != 200 || asked[gemini] != 1 {
		t.Fatalf("the relay's other model: %d %s (asked %v)", code, body, asked)
	}
	// and Opus, still refused upstream, isn't asked again before its reset
	if asked[opus] != 1 {
		t.Fatalf("Opus was asked %d times", asked[opus])
	}
}
