package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"

	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// overloadedPool signs in Codex accounts me (acct-1) and spares (acct-2
// on), and serves ChatGPT's backend: acct-1 out of its allowance for two
// hours, every other account ChatGPT's 529 server_is_overloaded with the
// given Retry-After ("" for none), or the answer when its account is in
// answers. It says when each account was asked.
func overloadedPool(t *testing.T, retryAfter string, answers []string, spares ...string) func() map[string][]time.Time {
	t.Helper()
	codexSignedIn(t, spares...)
	var mu sync.Mutex
	asked := map[string][]time.Time{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		acct := r.Header.Get("chatgpt-account-id")
		mu.Lock()
		asked[acct] = append(asked[acct], time.Now())
		mu.Unlock()
		for _, a := range answers {
			if a == acct {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, sse(
					`data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
					`data: {"type":"response.output_text.delta","delta":"pong"}`,
					`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`))
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if acct == "acct-1" {
			w.WriteHeader(429)
			io.WriteString(w, `{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached","plan_type":"plus","resets_in_seconds":7200}}`)
			return
		}
		if retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.WriteHeader(529)
		io.WriteString(w, chatgptOverloaded)
	}))
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	return func() map[string][]time.Time {
		mu.Lock()
		defer mu.Unlock()
		out := map[string][]time.Time{}
		for k, v := range asked {
			out[k] = append([]time.Time(nil), v...)
		}
		return out
	}
}

func TestOverloadAfterAccountQuotaEndsTheRequest(t *testing.T) {
	for _, after := range []string{"", "1", "2", "600"} {
		t.Run("retry-after="+after, func(t *testing.T) {
			asked := overloadedPool(t, after, []string{"acct-3"}, "b@example.com", "c@example.com", "d@example.com")
			serveOn(t, "off", "off-key", []string{"gpt-5.5"}, http.NotFoundHandler())
			typeCodexModels(t, "gpt-5.5")
			orderedTestGroup(t, "gpt-5.5", "codex/gpt-5.5")
			s := New()
			for i := range 5 {
				start := time.Now()
				rec := turnAs(s, true, "auto/gpt-5.5")
				if rec.Code != 529 || rec.Body.String() != chatgptOverloaded || rec.Header().Get("Retry-After") != after {
					t.Fatalf("turn %d: %d %s Retry-After %q", i, rec.Code, rec.Body, rec.Header().Get("Retry-After"))
				}
				if took := time.Since(start); took >= time.Second {
					t.Errorf("waited %v for Retry-After %s", took, after)
				}
				got := asked()
				if len(got) != 2 || len(got["acct-1"]) != 1 || len(got["acct-2"]) != i+1 {
					t.Fatalf("turn %d, calls %v", i, got)
				}
			}
		})
	}
}

func TestDirectRequestsWithSparesReachTheClientIndependently(t *testing.T) {
	asked := overloadedPool(t, "600", []string{"acct-3"}, "b@example.com", "c@example.com")
	s := New()
	for i := range 20 {
		rec := turnAs(s, true, "gpt-5.5")
		if rec.Code != 429 || !strings.Contains(rec.Body.String(), "usage_limit_reached") {
			t.Fatalf("turn %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if got := asked(); len(got) != 1 || len(got["acct-1"]) != 20 {
		t.Fatalf("calls %v", got)
	}
}
