package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// spentBackend is the ChatGPT backend turning every turn away as refuse
// does, counting what it was asked.
type spentBackend struct {
	refuse func(w http.ResponseWriter)
	n      atomic.Int32
}

func (b *spentBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.n.Add(1)
	// no Content-Type unless refuse says one, as the backend streams
	w.Header()["Content-Type"] = nil
	b.refuse(w)
}

// spentAccount is Codex signed in to ChatGPT with its one account, the
// ChatGPT backend b, and the Codex subscription falling back to fb/m
// when fallback is set.
func spentAccount(t *testing.T, b *spentBackend, fallback bool) *scripted {
	t.Helper()
	codexSignedIn(t)
	up := httptest.NewServer(b)
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	fb := &scripted{replies: []reply{{200, "text/event-stream", sse(
		`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"from the fallback"}`,
		`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"f1","status":"completed","output":[]}}`)}}}
	if fallback {
		responsesOn(t, "fb", fb)
		if err := provider.Save(provider.Provider{ID: "codex", Fallback: []string{"fb/m"}}); err != nil {
			t.Fatal(err)
		}
	}
	if id, routed := codexAccounts(httptest.NewRequest("POST", CodexPath+"/responses", nil), "gpt-5.5"); routed {
		t.Fatalf("one account goes through routing as %s", id)
	}
	return fb
}

func TestCodexOneAccountSpentIgnoresLegacyFallback(t *testing.T) {
	for _, x := range codexSpent {
		t.Run(x.name, func(t *testing.T) {
			b := &spentBackend{refuse: x.refuse}
			fb := spentAccount(t, b, true)
			code, body := codexPost(t, oneAccountTurn)
			want := httptest.NewRecorder()
			x.refuse(want)
			if code != want.Code || strings.Contains(body, "from the fallback") || (code >= 400 && body != want.Body.String()) || (code == 200 && !strings.Contains(body, "response.failed") && !strings.Contains(body, "error")) {
				t.Fatalf("%d %q", code, body)
			}
			if b.n.Load() != 1 || fb.n != 0 {
				t.Fatalf("ChatGPT asked %d times, the fallback %d", b.n.Load(), fb.n)
			}
		})
	}
}

// With no fallback set, Codex still has the backend's own refusal, as it
// had (TestCodexOwnModelOneAccountRelayed): nowhere else to go.
func TestCodexOneAccountSpentNoFallbackRelayed(t *testing.T) {
	b := &spentBackend{refuse: codexSpent[0].refuse}
	spentAccount(t, b, false)
	code, body := codexPost(t, oneAccountTurn)
	if code != 429 || !strings.Contains(body, "usage_limit_reached") || b.n.Load() != 1 {
		t.Fatalf("%d %q, asked %d", code, body, b.n.Load())
	}
}

func TestCodexOneAccountSpentDoesNotEnterAGroup(t *testing.T) {
	b := &spentBackend{refuse: codexSpent[0].refuse}
	spentAccount(t, b, false)
	a := &scripted{replies: []reply{{200, "", chatSSEReply("from the group")}}}
	serveOn(t, "a", "ka", []string{"gpt-5.5"}, a)
	typeCodexModels(t, "gpt-5.5")
	orderedTestGroup(t, "gpt-5.5", "codex/gpt-5.5", "a/gpt-5.5")
	code, body := codexPost(t, oneAccountTurn)
	if code != 429 || !strings.Contains(body, "usage_limit_reached") || b.n.Load() != 1 || a.n != 0 {
		t.Fatalf("%d %q, ChatGPT asked %d, the group's API %d", code, body, b.n.Load(), a.n)
	}
}

// A sign-in the backend refuses (401) goes to Codex as it came, fallback
// or not: Codex renews its own token on it, which a fallback's answer
// would keep it from doing.
func TestCodexOneAccountSignInRefusedNotFallenBack(t *testing.T) {
	b := &spentBackend{refuse: func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(401)
		w.Write([]byte(`{"error":{"message":"Provided authentication token is expired. Please try signing in again.","code":"token_expired"}}`))
	}}
	fb := spentAccount(t, b, true)
	code, body := codexPost(t, oneAccountTurn)
	if code != 401 || !strings.Contains(body, "token_expired") || fb.n != 0 {
		t.Fatalf("%d %q, fallback asked %d", code, body, fb.n)
	}
}
