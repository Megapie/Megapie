package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// qoderBlocked is what the Qoder plugin answers, from 0.2.82, when Qoder's
// content safety check refuses the conversation with its HTTP 406
// "Session blocked" (plugins#1264, pedh): a 400 whose error type is
// content_filter, Qoder's 406 kept as the code, Qoder's words first.
const qoderBlocked = `{"error":{"message":"Session blocked — Qoder's content safety check refused this conversation (406); sent again with the same history it is refused again, so start a new conversation","type":"content_filter","code":406}}`

// qoderBlockedBefore is what the plugin answered up to 0.2.81: the 406
// passed through as a qoder_error, which magpie reads as no refusal.
const qoderBlockedBefore = `{"error":{"message":"Session blocked","type":"qoder_error","code":406}}`

// mixedGroup is a group whose first member is a plugin's model, answered
// with status and body, and whose second is another provider's, which
// answers; it returns the server and how often each was asked.
func mixedGroup(t *testing.T, status int, body string) (*Server, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var plugin, other atomic.Int32
	pid := besideFake(t, "fakeco", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		plugin.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		other.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"c","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"from other"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "other", Name: "Other", Models: []string{"fake-1"}, Chat: up.URL + "/v1", Key: "k"}); err != nil {
		t.Fatal(err)
	}
	orderedTestGroup(t, "fake-1", pid+"/fake-1", "other/fake-1")
	return New(), &plugin, &other
}

const mixedAsk = `{"model":"auto/fake-1","messages":[{"role":"user","content":"hi"}]}`

func TestPluginContentFilterStopsOnItsOriginalProvider(t *testing.T) {
	s, plugin, other := mixedGroup(t, http.StatusBadRequest, qoderBlocked)
	status, got := sendTo(s, "/v1/chat/completions", mixedAsk)
	if status != 400 || got != qoderBlocked {
		t.Fatalf("status %d: %s", status, got)
	}
	if plugin.Load() != 1 || other.Load() != 0 {
		t.Fatalf("the plugin was asked %d times, the other provider %d; want 1 and 0", plugin.Load(), other.Load())
	}
	route := lastRoute(s)
	if len(route.Tries) != 1 || route.Tries[0].Status != 400 || route.Tries[0].Fail != failRefused || route.Tries[0].Rest != nil {
		t.Fatalf("tries: %+v", route.Tries)
	}
}

func TestPluginContentFilterIgnoresLegacyRetries(t *testing.T) {
	s, plugin, other := mixedGroup(t, http.StatusBadRequest, qoderBlocked)
	refusalRetries(t, 5)
	status, got := sendTo(s, "/v1/chat/completions", mixedAsk)
	if status != 400 || got != qoderBlocked || !strings.Contains(got, "Session blocked") {
		t.Fatalf("status %d: %s", status, got)
	}
	if plugin.Load() != 1 || other.Load() != 0 {
		t.Fatalf("the plugin was asked %d times, the other provider %d; want 1 and 0", plugin.Load(), other.Load())
	}
	if route := lastRoute(s); len(route.Tries) != 1 || route.Tries[0].Fail != failRefused || route.Tries[0].Rest != nil {
		t.Fatalf("tries: %+v", route.Tries)
	}
}

// A bare 406 with no content_filter type is not read as a refusal: only
// the plugin's word makes it one, not the status, which another vendor
// may mean otherwise. The group ends at it, as pedh's did on 0.2.71.
func TestPluginBare406IsNoRefusal(t *testing.T) {
	s, plugin, other := mixedGroup(t, http.StatusNotAcceptable, qoderBlockedBefore)
	status, got := sendTo(s, "/v1/chat/completions", mixedAsk)
	if status != http.StatusNotAcceptable || got != qoderBlockedBefore || plugin.Load() != 1 || other.Load() != 0 {
		t.Fatalf("status %d, the plugin asked %d times, the other provider %d", status, plugin.Load(), other.Load())
	}
}
