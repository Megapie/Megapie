package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// askQueuedGroup sends one request to a provider of keys accounts, in order,
// whose upstream answers every try with code, Retry-After and body, and
// says how many times the upstream was asked and what the agent was told.
func askQueuedGroup(t *testing.T, keys, code int, body string) (asked, told int) {
	t.Helper()
	u := &busyUpstream{replies: []busyReply{{code: code, retryAfter: "0.04", body: body}}}
	fresh(t)
	up := httptest.NewServer(u)
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "a", Name: "A", Key: "k0", Models: []string{"m"}, Chat: up.URL + "/v1", Routing: "order"}
	for i := 1; i < keys; i++ {
		p.Keys = append(p.Keys, provider.KeyAccount{Key: string(rune('0' + i))})
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	s := New()

	gw := httptest.NewServer(s.Handler())
	t.Cleanup(gw.Close)
	res, err := http.Post(gw.URL+"/v1/chat/completions", "application/json", strings.NewReader(singleAsk(false)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(res.Body)
	if err != nil || string(got) != body || res.Header.Get("Retry-After") != "0.04" {
		t.Errorf("got %q %v %v", got, res.Header, err)
	}
	res.Body.Close()
	return u.asked(), res.StatusCode
}

func TestQueuedOrOverloadedReplyReachesClient(t *testing.T) {
	for _, body := range []string{
		`{"error":{"message":"Qoder queued the request for efficient (this plan's queue: p3, 3 ahead); try again in 30s","type":"qoder_error","code":503}}`,
		`{"error":{"message":"Qoder is busy for efficient (this plan's queue: p3); try again in 30s","type":"qoder_error","code":503}}`,
		`{"error":{"message":"Request queue is full, please retry later","type":"server_error"}}`,
		`{"error":{"message":"当前排队人数较多，请稍后重试","type":"new_api_error"}}`,
		`{"error":{"message":"upstream overloaded, please try again","type":"api_error"}}`,
	} {
		if n, code := askQueuedGroup(t, 3, 503, body); n != 1 || code != 503 {
			t.Fatalf("%d requests, got %d for %s", n, code, body)
		}
	}
}
