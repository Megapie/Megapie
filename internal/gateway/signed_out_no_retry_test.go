package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// signedOutAsks are one request in each protocol an agent speaks, for
// model.
func signedOutAsks(model string) map[string][2]string {
	return map[string][2]string{
		"messages":  {"/v1/messages", `{"model":"` + model + `","max_tokens":50,"messages":[{"role":"user","content":"hi"}]}`},
		"stream":    {"/v1/messages", `{"model":"` + model + `","max_tokens":50,"stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		"responses": {"/v1/responses", `{"model":"` + model + `","stream":true,"input":"hi"}`},
		"chat":      {"/v1/chat/completions", `{"model":"` + model + `","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
	}
}

func askedAndTold(s *Server, path, auth, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// toldNoRetry checks a refusal's status and whether it says not to ask again.
func toldNoRetry(t *testing.T, name string, rec *httptest.ResponseRecorder, status int, stop bool) {
	t.Helper()
	want := ""
	if stop {
		want = "false"
	}
	if got := rec.Header().Get("X-Should-Retry"); rec.Code != status || got != want {
		t.Errorf("%s: told %d with X-Should-Retry %q, want %d with %q: %.300s", name, rec.Code, got, status, want, rec.Body.String())
	}
}

// chatGPTRefuses stands in for the ChatGPT backend with every access token
// refused, said so in reply; tokens answers the refreshes.
func chatGPTRefuses(t *testing.T, reply string, tokens http.HandlerFunc) *atomic.Int32 {
	var calls atomic.Int32
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, reply)
	}))
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	tk := httptest.NewServer(tokens)
	t.Cleanup(tk.Close)
	t.Cleanup(provider.CodexTokenURLForTest(tk.URL))
	return &calls
}

const chatGPTRevoked = `{"error":{"message":"Encountered invalidated oauth token for user, failing request","code":"token_revoked"},"status":401}`

func refreshSays(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

func TestRevokedSignInsDoNotOverrideClientRetryPolicy(t *testing.T) {
	for name, ask := range signedOutAsks("codex/gpt-5.5") {
		t.Run(name, func(t *testing.T) {
			codexSignedIn(t, "spare@example.com")
			calls := chatGPTRefuses(t, chatGPTRevoked, refreshSays(401, `{"error":{"message":"Your refresh token has been invalidated.","code":"refresh_token_invalidated"}}`))
			s := New()
			toldNoRetry(t, "first", askedAndTold(s, ask[0], "", ask[1]), 401, false)
			if n := calls.Load(); n != 1 || codexLapsed(t, "spare@example.com") != "" {
				t.Fatalf("first request used %d accounts or marked the spare", n)
			}
			toldNoRetry(t, "second", askedAndTold(s, ask[0], "", ask[1]), 401, false)
			if n := calls.Load(); n != 2 {
				t.Fatalf("two turns made %d calls", n)
			}
			for _, user := range []string{"me@example.com", "spare@example.com"} {
				if why := codexLapsed(t, user); !strings.Contains(why, "sign in again") {
					t.Errorf("%s's row says %q, want it to say to sign in again", user, why)
				}
			}
			if ask[0] == "/v1/messages" {
				toldNoRetry(t, "with a Claude sign-in", askedAndTold(s, ask[0], "Bearer sk-ant-oat01-"+strings.Repeat("a", 24), ask[1]), 502, false)
				if n := calls.Load(); n != 2 {
					t.Fatalf("revoked login sent again: %d", n)
				}
			}
		})
	}
}

// An account the next request may be answered on is not said to be out for
// good: its token was renewed after the refusal, or the renewal got no
// answer and says nothing of the sign-in.
func TestSignInThatMayComeBackIsAskedAgain(t *testing.T) {
	fresh := `{"id_token":"","access_token":"h.eyJleHAiOjQxMDI0NDQ4MDB9.s","refresh_token":"r-new"}`
	for _, c := range []struct {
		name, reply string
		tokens      http.HandlerFunc
	}{
		{"revoked and refreshed", chatGPTRevoked, refreshSays(200, fresh)},
		{"revoked, the refresh unanswered", chatGPTRevoked, refreshSays(503, `{}`)},
		{"expired", `{"error":{"message":"Provided authentication token is expired. Please try signing in again.","code":"token_expired"},"status":401}`, refreshSays(200, fresh)},
	} {
		t.Run(c.name, func(t *testing.T) {
			codexSignedIn(t)
			chatGPTRefuses(t, c.reply, c.tokens)
			ask := signedOutAsks("codex/gpt-5.5")["messages"]
			rec := askedAndTold(New(), ask[0], "", ask[1])
			toldNoRetry(t, "told", rec, 401, false)
			if why := codexLapsed(t, "me@example.com"); why != "" {
				t.Errorf("its row says %q, want nothing", why)
			}
		})
	}
}

func TestRefusedKeyLeavesRetryToClient(t *testing.T) {
	const bad = `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error","code":"invalid_api_key"}}`
	refuse := func(asked *atomic.Int32) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			asked.Add(1)
			refreshSays(401, bad)(w, r)
		}
	}
	for name, ask := range signedOutAsks("a/m") {
		t.Run(name, func(t *testing.T) {
			fresh(t)
			var asked atomic.Int32
			serveOn(t, "a", "k1", []string{"m"}, refuse(&asked), "k2", "k3")
			s := New()
			for i := int32(1); i <= 2; i++ {
				rec := askedAndTold(s, ask[0], "", ask[1])
				toldNoRetry(t, "refused", rec, 401, false)
				if asked.Load() != i || !strings.Contains(rec.Body.String(), "Incorrect API key provided") {
					t.Fatalf("after %d calls got %d requests and %d %s", i, asked.Load(), rec.Code, rec.Body)
				}
			}
		})
	}
	ask := signedOutAsks("auto/m")["messages"]
	group := func(t *testing.T) {
		orderedTestGroup(t, "m", "a/m", "b/m")
	}
	t.Run("another could answer", func(t *testing.T) {
		fresh(t)
		var asked atomic.Int32
		serveOn(t, "a", "k", []string{"m"}, refuse(&asked))
		var other atomic.Int32
		serveOn(t, "b", "k", []string{"m"}, vendorSays(&other, 200, "unused"))
		group(t)
		toldNoRetry(t, "told", askedAndTold(New(), ask[0], "", ask[1]), 401, false)
		if asked.Load() != 1 || other.Load() != 0 {
			t.Fatalf("requests %d/%d", asked.Load(), other.Load())
		}
	})
	t.Run("another is unavailable", func(t *testing.T) {
		fresh(t)
		var asked, busy atomic.Int32
		serveOn(t, "a", "k", []string{"m"}, refuse(&asked))
		serveOn(t, "b", "k", []string{"m"}, vendorSays(&busy, 503, "upstream unavailable"))
		group(t)
		s := New()
		for i := int32(1); i <= 3; i++ {
			rec := askedAndTold(s, ask[0], "", ask[1])
			if got := rec.Header().Get("X-Should-Retry"); rec.Code != 401 || asked.Load() != i || busy.Load() != 0 || got != "" {
				t.Errorf("told %d with X-Should-Retry %q while b is only down: %.200s", rec.Code, got, rec.Body.String())
			}
		}
	})
	t.Run("errors as they come", func(t *testing.T) {
		fresh(t)
		up := httptest.NewServer(refuse(new(atomic.Int32)))
		t.Cleanup(up.Close)
		if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Chat: up.URL + "/v1", PassErrors: true}); err != nil {
			t.Fatal(err)
		}
		ask := signedOutAsks("a/m")["chat"]
		toldNoRetry(t, "told", askedAndTold(New(), ask[0], "", ask[1]), 401, false)
	})
	t.Run("counting tokens", func(t *testing.T) {
		fresh(t)
		up := httptest.NewServer(refuse(new(atomic.Int32)))
		t.Cleanup(up.Close)
		if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Anthropic: up.URL}); err != nil {
			t.Fatal(err)
		}
		toldNoRetry(t, "told", askedAndTold(New(), "/v1/messages/count_tokens", "", `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`), 401, false)
	})
}

// A Remote magpie's 401 may be an account's of its own that it renews for
// the next request: it is told not to be asked again only when that magpie
// said so.
func TestRemoteMagpies401SaysWhatItSaid(t *testing.T) {
	for _, said := range []string{"", "false"} {
		t.Run("said "+said, func(t *testing.T) {
			fresh(t)
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if said != "" {
					w.Header().Set("X-Should-Retry", said)
				}
				refreshSays(401, `{"type":"error","error":{"type":"authentication_error","message":"token expired"}}`)(w, r)
			}))
			t.Cleanup(up.Close)
			if err := provider.Save(provider.Provider{ID: "office", Name: "Office", Preset: provider.RemoteMagpiePreset, Key: "k", Models: []string{"m"},
				Chat: up.URL + "/v1", Anthropic: up.URL, Responses: up.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
			ask := signedOutAsks("office/m")["messages"]
			toldNoRetry(t, "told", askedAndTold(New(), ask[0], "", ask[1]), 401, said != "")
		})
	}
}

func TestClaudeSignedOutKeepsLoginStateSeparateFromRetryPolicy(t *testing.T) {
	for _, c := range []struct {
		words string
		gone  bool
	}{
		{"OAuth token revoked · Please run /login", true},
		{"Authentication error · This may be a temporary network issue, please try again", false},
	} {
		t.Run(c.words, func(t *testing.T) {
			claudeMadeFirst(t, false)
			claudeAlone(t)
			claudeSaysAuth(t, filepath.Join(t.TempDir(), "calls"), "authentication_failed", c.words)
			s := New()
			t.Cleanup(s.subscription.abortAll)
			for _, turn := range []string{"first", "second"} {
				rec := askClaudeModel(s, turn)
				if got := rec.Header().Get("X-Should-Retry"); rec.Code != 502 || got != "" {
					t.Errorf("%s: told %d with X-Should-Retry %q, want 502 with no retry override: %.300s", turn, rec.Code, got, rec.Body.String())
				}
			}
			lapsed := false
			for _, l := range provider.Logins("claude") {
				lapsed = lapsed || l.User == "a@example.com" && l.Lapsed != ""
			}
			if lapsed != c.gone {
				t.Errorf("the account's row says signed out: %v, want %v", lapsed, c.gone)
			}
		})
	}
}

func TestPluginSignedOutDoesNotOverrideClientRetryPolicy(t *testing.T) {
	bun := testenv.Bun(t)
	fresh(t)
	t.Setenv("MAGPIE_BUN", bun)
	var asked atomic.Int32
	signedOutMember(t, &asked)
	ask := signedOutAsks("fakeco/fake-1")["messages"]
	s := New()
	for i, name := range []string{"first", "second"} {
		rec := askedAndTold(s, ask[0], "", ask[1])
		toldNoRetry(t, name, rec, 401, false)
		if n := asked.Load(); n != int32(i+1) || !strings.Contains(rec.Body.String(), "sign-in has expired") {
			t.Fatalf("%s: %d calls: %s", name, n, rec.Body)
		}
	}
}
