package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// busyUpstream answers each request with the next of its replies, the
// last one again once they run out, and counts what it was asked.
type busyUpstream struct {
	mu      sync.Mutex
	replies []busyReply
	n       int
}

type busyReply struct {
	code       int
	retryAfter string
	body       string
}

func (u *busyUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.ReadAll(r.Body)
	u.mu.Lock()
	x := u.replies[min(u.n, len(u.replies)-1)]
	u.n++
	u.mu.Unlock()
	if x.retryAfter != "" {
		w.Header().Set("Retry-After", x.retryAfter)
	}
	if !strings.HasPrefix(x.body, "{") {
		w.Header().Set("Content-Type", "text/event-stream")
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(x.code)
	io.WriteString(w, x.body)
}

func (u *busyUpstream) asked() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.n
}

// Anthropic's own rate limit reply.
const rateLimited = `{"type":"error","error":{"type":"rate_limit_error","message":"Rate limited, please retry shortly"}}`

// busyProvider saves provider a, served by u, alone: no group.
func busyProvider(t *testing.T, u *busyUpstream) *Server {
	t.Helper()
	fresh(t)
	up := httptest.NewServer(u)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Anthropic: up.URL}); err != nil {
		t.Fatal(err)
	}
	return New()
}

func singleAsk(stream bool) string {
	s := "false"
	if stream {
		s = "true"
	}
	return `{"model":"a/m","max_tokens":10,"stream":` + s + `,"messages":[{"role":"user","content":"hi"}]}`
}

func TestSingleProviderClientOwnsBackoff(t *testing.T) {
	for _, stream := range []bool{true, false} {
		for _, after := range []string{"", "1", "300", "7200"} {
			u := &busyUpstream{replies: []busyReply{{429, after, rateLimited}, {200, "", anthropicAnswerWhole}}}
			h := busyProvider(t, u).Handler()
			res := keysCall(h, "POST", "/v1/messages", fromHere, "", singleAsk(stream))
			if res.Code != 429 || res.Body.String() != rateLimited || res.Header().Get("Retry-After") != after || u.asked() != 1 {
				t.Fatalf("stream=%v wait=%q: %d %s (%d sends)", stream, after, res.Code, res.Body, u.asked())
			}
			res = keysCall(h, "POST", "/v1/messages", fromHere, "", singleAsk(stream))
			if res.Code != 200 || !strings.Contains(res.Body.String(), "from b") || u.asked() != 2 {
				t.Fatalf("client retry: %d %s (%d sends)", res.Code, res.Body, u.asked())
			}
		}
	}
}
