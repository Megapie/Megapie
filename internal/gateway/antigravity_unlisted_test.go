package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// unlistedArgon signs in two Google accounts, a and b, whose own lists are
// lists', and answers requests: a refuses Gemini 4 as refuse says, everyone
// else answers. It returns the server, the turn and who was asked.
func unlistedArgon(t *testing.T, lists map[string][]string, refuse func() (int, string)) (*Server, func(secret ...string) (int, string), func() []string) {
	t.Helper()
	googleAccounts(t, []string{"a@example.com", "b@example.com"}, "gemini-4-argon")
	for user, ids := range lists {
		var ms []catalog.Model
		for _, id := range ids {
			ms = append(ms, catalog.Model{ID: id})
		}
		sum := sha256.Sum256([]byte(user))
		if err := catalog.SaveLive("gemini@"+hex.EncodeToString(sum[:5]), "", ms); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var asked []string
	s := New()
	s.client = &http.Client{Transport: countTransport(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		asked = append(asked, who)
		mu.Unlock()
		if who == "a@example.com" && strings.Contains(string(b), "argon") {
			code, body := refuse()
			rec.Header().Set("Content-Type", "application/json")
			rec.WriteHeader(code)
			io.WriteString(rec, body)
			return rec.Result(), nil
		}
		rec.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(rec, sse(`data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"from `+who+`"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":3}}}`))
		return rec.Result(), nil
	})}
	turn := func(secret ...string) (int, string) {
		body := `{"model":"gemini/gemini-4-argon","stream":false,"messages":[{"role":"user","content":"hi"}]}`
		rec := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
		for _, k := range secret {
			r.Header.Set("Authorization", "Bearer "+k)
		}
		s.Handler().ServeHTTP(rec, r)
		return rec.Code, rec.Body.String()
	}
	whoAsked := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := slices.Clone(asked)
		asked = nil
		return out
	}
	return s, turn, whoAsked
}

// Google's real refusal of a model the account isn't given (#3027):
// a 404 NOT_FOUND from Code Assist.
const codeAssistNotFound = `{"error":{"code":404,"message":"Requested entity was not found.","status":"NOT_FOUND"}}`

func TestUnlistedAccountNotAskedAfterModelRefused(t *testing.T) {
	s, turn, asked := unlistedArgon(t, map[string][]string{
		"a@example.com": {"gemini-3.8-flash", "gemini-4-argon"},
		"b@example.com": {"gemini-3.8-flash"},
	}, func() (int, string) { return 404, codeAssistNotFound })
	code, out := turn()
	checkReply(t, code, out, 404, "Requested entity was not found")
	if got := asked(); !slices.Equal(got, []string{"a@example.com"}) {
		t.Fatalf("asked %v", got)
	}
	rt := lastRoute(s)
	if slices.ContainsFunc(rt.Order, func(w Weighed) bool { return w.Who == "b@example.com" && !w.Unlisted }) || !slices.ContainsFunc(rt.Left, func(w Weighed) bool { return w.Who == "b@example.com" }) {
		t.Errorf("unlisted account: order %+v left %+v", rt.Order, rt.Left)
	}
	if len(rt.Tries) != 1 || rt.Tries[0].Status != 404 || rt.Tries[0].Rest != nil {
		t.Errorf("tries: %+v", rt.Tries)
	}
	if _, ok := restOf("gemini@a@example.com"); ok {
		t.Error("a's refusal of Gemini 4 rested the whole account")
	}
}

// A refusal that isn't about the model (Google's own 403 and 429
// bodies) leaves the accounts whose list lacks it alone, as before: they
// would only refuse it too.
func TestUnlistedAccountNotAskedForOtherRefusals(t *testing.T) {
	for _, c := range []struct {
		name, body string
		code       int
	}{
		{"denied", `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`, 403},
		{"capacity", `{"error":{"code":429,"message":"You have exhausted your capacity on this model. Your quota will reset after 3h2m1s.","status":"RESOURCE_EXHAUSTED"}}`, 429},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, turn, asked := unlistedArgon(t, map[string][]string{
				"a@example.com": {"gemini-3.8-flash", "gemini-4-argon"},
				"b@example.com": {"gemini-3.8-flash"},
			}, func() (int, string) { return c.code, c.body })
			code, out := turn()
			if code < 400 {
				t.Fatalf("got %d %s, want a's refusal", code, out)
			}
			if slices.Contains(asked(), "b@example.com") {
				t.Error("b, whose list lacks the model, was asked over a refusal not about the model")
			}
		})
	}
}

// A gateway key held to some accounts (#905) isn't given an unlisted
// account it may not use: the refusal reaches its agent, as before.
func TestUnlistedAccountHeldFromKey(t *testing.T) {
	_, turn, asked := unlistedArgon(t, map[string][]string{
		"a@example.com": {"gemini-3.8-flash", "gemini-4-argon"},
		"b@example.com": {"gemini-3.8-flash"},
	}, func() (int, string) { return 404, codeAssistNotFound })
	keys, secrets := newCaller(t, "Held")
	if _, err := access.Update("accounts-key", access.Change{Key: keys[0].ID, Accounts: []string{"gemini/a@example.com"}}); err != nil {
		t.Fatal(err)
	}
	if code, out := turn(secrets[0]); code != 404 {
		t.Fatalf("got %d %s, want a's 404", code, out)
	}
	if got := asked(); !slices.Equal(got, []string{"a@example.com"}) {
		t.Errorf("asked %v, want a alone", got)
	}
}

func TestUnlistedAccountAndOldFallbackAreNotAsked(t *testing.T) {
	_, turn, asked := unlistedArgon(t, map[string][]string{
		"a@example.com": {"gemini-3.8-flash", "gemini-4-argon"},
		"b@example.com": {"gemini-3.8-flash"},
	}, func() (int, string) { return 404, codeAssistNotFound })
	if err := provider.Save(provider.Provider{ID: "gemini", Fallback: []string{"gemini/gemini-3.8-flash"}}); err != nil {
		t.Fatal(err)
	}
	code, out := turn()
	checkReply(t, code, out, 404, "Requested entity was not found")
	if got := asked(); !slices.Equal(got, []string{"a@example.com"}) {
		t.Errorf("asked %v", got)
	}
}
