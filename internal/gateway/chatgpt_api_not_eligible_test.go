package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// siwcNotEligibleBody is OpenAI's refusal of a ChatGPT account it won't let
// share its plan through the API, its message as zyh6036's model test
// showed it on X ("403 · The ChatGPT user is not eligible for subscription
// sharing."), as a detail, the shape OpenAI's docs give a refusal before
// the stream.
const siwcNotEligibleBody = `{"detail":"The ChatGPT user is not eligible for subscription sharing."}`

// siwcAccountsAt signs ChatGPT API accounts in (users, the first in use),
// each with the token "at-<user>", asked at a server answering with up.
func siwcAccountsAt(t *testing.T, users []string, up http.HandlerFunc) string {
	t.Helper()
	fresh(t)
	t.Setenv("XDG_DATA_HOME", filepath.Join(os.Getenv("HOME"), ".local", "share"))
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	t.Cleanup(provider.SIWCForTest(srv.URL, srv.URL+"/v1"))
	var logins []map[string]any
	for i, u := range users {
		auth, _ := json.Marshal(map[string]any{
			"clientId": "oaiapp_1", "hostId": "urn:uuid:00000000-0000-4000-8000-000000000000", "sub": "user-" + u,
			"email": u, "access": "at-" + u, "refresh": "rt-" + u,
			"expires": time.Now().Add(time.Hour), "scopes": []string{"chatgpt.tokens.use.direct"},
		})
		logins = append(logins, map[string]any{
			"agent": provider.ChatGPTAPIID, "user": u, "plan": "pro", "on": true, "active": i == 0, "auth": json.RawMessage(auth),
		})
	}
	dir := filepath.Dir(provider.Path())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(logins)
	if err := os.WriteFile(filepath.Join(dir, "logins.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return srv.URL + "/v1"
}

// siwcAnswer is a Responses stream that says text.
func siwcAnswer(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, sse(
		`data: {"type":"response.created","response":{"id":"r1","model":"gpt-6.3-astra"}}`,
		`data: {"type":"response.output_text.delta","delta":"`+text+`"}`,
		`data: {"type":"response.completed","response":{"id":"r1","status":"completed","usage":{"input_tokens":7,"output_tokens":1}}}`))
}

func siwcRefuse(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	io.WriteString(w, siwcNotEligibleBody)
}

func TestChatGPTAPINotEligibleStaysOnSelectedAccount(t *testing.T) {
	var asked []string
	siwcAccountsAt(t, []string{"a@example.com", "b@example.com"}, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer at-")
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		asked = append(asked, who)
		if who == "a@example.com" {
			siwcRefuse(w)
			return
		}
		siwcAnswer(w, "from b")
	})
	s := New()
	ask := `{"model":"chatgpt-api/gpt-6.3-astra","stream":false,"messages":[{"role":"user","content":"hi"}]}`
	for turn := 1; turn <= 3; turn++ {
		asked = nil
		code, out := sendTo(s, "/v1/chat/completions", ask)
		checkReply(t, code, out, 403, "not eligible for subscription sharing")
		if !slices.Equal(asked, []string{"a@example.com"}) {
			t.Fatalf("turn %d: %v", turn, asked)
		}
		if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Fail != failRestricted || r.Tries[0].Rest != nil {
			t.Fatalf("tries %+v", r.Tries)
		}
	}
	const key = provider.ChatGPTAPIID + "@a@example.com"
	checkNoAccountPenalty(t, key, provider.ChatGPTAPIID+"@b@example.com")

}

// siwcEchoedBody is OpenAI's 400 for a value it doesn't take, which quotes
// the value the request sent: here a caller's "include" set to the words
// of the not-eligible refusal.
const siwcEchoedBody = `{"error":{"message":"Invalid value: 'The ChatGPT user is not eligible for subscription sharing.'. Supported values are: 'reasoning.encrypted_content', 'message.output_text.logprobs'.","type":"invalid_request_error","param":"include","code":"invalid_value"}}`

// A request whose own value OpenAI quotes back in a 400 can carry the
// not-eligible words, and anyone with a gateway key writes the request:
// such a 400 never switches the owner's ChatGPT API account off. Before,
// any 4xx with the words rested it as ineligible, across restarts, until
// the owner checked it again.
func TestChatGPTAPINotEligibleWordsEchoedRestNothing(t *testing.T) {
	siwcAccountsAt(t, []string{"a@example.com"}, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, siwcEchoedBody)
	})
	s := New()
	ask := `{"model":"chatgpt-api/gpt-6.3-astra","stream":false,"messages":[{"role":"user","content":"hi"}]}`
	if code, out := sendTo(s, "/v1/chat/completions", ask); code != http.StatusBadRequest {
		t.Fatalf("the turn: %d %s, want OpenAI's 400", code, out)
	}
	if rest, ok := restOf(provider.ChatGPTAPIID + "@a@example.com"); ok && (rest.By == "ineligible" || rest.Why == failRestricted || time.Until(rest.Until) > time.Hour) {
		t.Fatalf("an echoed 400 rested the account: %+v", rest)
	}
}

func TestChatGPTAPINotEligibleAlone(t *testing.T) {
	n, back := 0, false
	siwcAccountsAt(t, []string{"a@example.com"}, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		n++
		if back {
			siwcAnswer(w, "back")
			return
		}
		siwcRefuse(w)
	})
	s := New()
	for i, ask := range []struct{ path, body string }{
		{"/v1/chat/completions", `{"model":"chatgpt-api/gpt-6.3-astra","stream":false,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/messages", `{"model":"chatgpt-api/gpt-6.3-astra","max_tokens":50,"stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/responses", `{"model":"chatgpt-api/gpt-6.3-astra","stream":true,"input":"hi"}`},
	} {
		code, out := sendTo(s, ask.path, ask.body)
		if code != 403 || !strings.Contains(out, "not eligible for subscription sharing") || n != i+1 {
			t.Fatalf("%s: %d %s", ask.path, code, out)
		}
	}
	checkNoAccountPenalty(t, provider.ChatGPTAPIID+"@a@example.com")
	back = true
	if code, out := sendTo(s, "/v1/chat/completions", `{"model":"chatgpt-api/gpt-6.3-astra","stream":false,"messages":[{"role":"user","content":"hi"}]}`); n != 4 || code != 200 || !strings.Contains(out, "back") {
		t.Fatalf("checked again: %d %s", code, out)
	}
}

func TestChatGPTAPINotEligibleDoesNotMoveWithinGroup(t *testing.T) {
	endpoint := siwcAccountsAt(t, []string{"a@example.com"}, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		siwcRefuse(w)
	})
	var otherCalls atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherCalls.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"from the key"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)
	}))
	t.Cleanup(other.Close)
	if err := provider.Save(provider.Provider{ID: "k", Name: "K", Key: "sk-k", Models: []string{"gpt-6.3-astra"}, Chat: other.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive(provider.ChatGPTAPIID, endpoint, []catalog.Model{{ID: "gpt-6.3-astra"}}); err != nil {
		t.Fatal(err)
	}
	orderedTestGroup(t, "gpt-6.3-astra", "chatgpt-api/gpt-6.3-astra", "k/gpt-6.3-astra")
	s := New()
	code, out := sendTo(s, "/v1/chat/completions", `{"model":"auto/gpt-6.3-astra","stream":false,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 403 || !strings.Contains(out, "not eligible for subscription sharing") || otherCalls.Load() != 0 {
		t.Fatalf("%d %s", code, out)
	}
	if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Fail != failRestricted {
		t.Fatalf("tries %+v", r.Tries)
	}
}

// Only a ChatGPT API account's refusal is read so: the same words from a
// key, a relay or a Codex account are theirs, and fail as before.
func TestChatGPTAPINotEligibleScoped(t *testing.T) {
	siwc := candidate{p: provider.Provider{ID: provider.ChatGPTAPIID, Account: &provider.Account{Agent: provider.ChatGPTAPIID, User: "u"}}}
	codex := candidate{p: provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: "u"}}}
	key := candidate{p: provider.Provider{ID: "openai", Key: "sk", Chat: "https://api.openai.com/v1"}}
	for _, c := range []struct {
		c      candidate
		status int
		body   string
		want   bool
	}{
		{siwc, 403, siwcNotEligibleBody, true},
		{siwc, 403, `{"error":{"message":"The ChatGPT user is not eligible for subscription sharing.","type":"invalid_request_error","code":"subscription_sharing_user_not_eligible"}}`, true},
		{siwc, 403, `{"detail":{"code":"subscription_sharing_user_not_eligible"}}`, true},
		{siwc, 403, `{"error":{"message":"Project does not have access to model","type":"invalid_request_error"}}`, false},
		{siwc, 500, siwcNotEligibleBody, false},
		// a 400 quoting the caller's own value back says the words, not
		// OpenAI: never read as the account's ruling
		{siwc, 400, siwcEchoedBody, false},
		{siwc, 400, `{"detail":"Invalid value 'subscription_sharing_user_not_eligible' for include"}`, false},
		{siwc, 422, `{"detail":"The ChatGPT user is not eligible for subscription sharing."}`, false},
		{codex, 403, siwcNotEligibleBody, false},
		{key, 403, siwcNotEligibleBody, false},
	} {
		text := readError([]byte(c.body))
		if got := text.failureOf(&c.c, c.status) == failRestricted; got != c.want {
			t.Errorf("%s %d %s: restricted %v, want %v", c.c.p.ID, c.status, c.body, got, c.want)
		}
	}
}
