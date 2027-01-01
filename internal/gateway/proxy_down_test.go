package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// A member whose proxy isn't listening never reached its vendor. The
// failure goes to the client, the next member is not asked, and the first
// is not set aside: the next request asks it again.
func TestProxyDownDoesNotRest(t *testing.T) {
	for _, scheme := range []string{"http", "socks5"} {
		t.Run(scheme, func(t *testing.T) {
			fresh(t)
			for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
				t.Setenv(k, "")
			}
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.ReadAll(r.Body)
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"id":"c","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"from b"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
			}))
			t.Cleanup(up.Close)
			down := deadAddr(t, up.Listener.Addr().String())
			t.Setenv("ALL_PROXY", scheme+"://"+down)
			for _, p := range []provider.Provider{
				{ID: "a", Name: "A", Key: "ka", Models: []string{"m"}, Chat: "http://a.test/v1"},
				{ID: "b", Name: "B", Key: "kb", Models: []string{"m"}, Chat: up.URL + "/v1"},
			} {
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			orderedTestGroup(t, "m", "a/m", "b/m")
			s := New()
			for i := 0; i < 2; i++ {
				code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
				if code != 502 || !strings.Contains(body, down) || strings.Contains(body, "from b") {
					t.Fatalf("request %d: %d %s", i, code, body)
				}
				r := lastRoute(s)
				if len(r.Tries) != 1 || len(r.Order) == 0 || r.Tries[0].ID != r.Order[0].ID || r.Order[0].Provider != "a" {
					t.Fatalf("request %d: a wasn't asked first: %+v", i, r.Tries)
				}
				if f := r.Tries[0]; f.Fail != "proxy" || f.Rest != nil || !strings.Contains(f.Error, down) {
					t.Fatalf("request %d: a's try %+v", i, f)
				}
			}
			restingUntil.Lock()
			n := len(restingUntil.m)
			restingUntil.Unlock()
			if n != 0 {
				t.Fatalf("%d set aside over a proxy that was down", n)
			}
		})
	}
}

// deadAddr is a loopback address a connect is refused at, for a proxy or
// a provider that is down. A port just let go is handed out again at once
// (Linux CI gave one to the next httptest server, so the "down" proxy
// answered; #8515 another test's vendor), so it is testenv.DeadAddr, whose
// port no listener can take while the test runs.
func deadAddr(t *testing.T, taken ...string) string {
	t.Helper()
	// a freed port isn't dead: the next listener is handed it (#8515)
	a := testenv.DeadAddr(t)
	if slices.Contains(taken, a) {
		t.Fatalf("dead address %s is one of the test's servers", a)
	}
	return a
}
