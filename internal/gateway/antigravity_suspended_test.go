package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// antigravitySuspended is Google's answer for an Antigravity account it
// suspended, as bestony's agent showed it on Discord (#feedback, 11-06):
// "Error 403, Message: Antigravity: This service has been disabled in this
// account for violation of Terms of Service. Please submit an appeal to
// continue using this product., Status: PERMISSION_DENIED".
const antigravitySuspended = `{"error":{"code":403,"message":"This service has been disabled in this account for violation of Terms of Service. Please submit an appeal to continue using this product.","status":"PERMISSION_DENIED"}}`

func TestAntigravitySuspensionIsReturnedToCaller(t *testing.T) {
	var asked []string
	s, askedUsage := googleGroupFor(t, []string{"u1@example.com", "u2@example.com"}, "gemini-3.8-flash", func(w http.ResponseWriter, r *http.Request) {
		who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		asked = append(asked, who)
		if who == "u1@example.com" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, antigravitySuspended)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"from u2"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":3}}}`))
	})
	turn := func(n int) (int, string) {
		body := fmt.Sprintf(`{"model":"gemini/gemini-3.8-flash","stream":false,"messages":[{"role":"user","content":"hi %d"}]}`, n)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
	for n := 1; n <= 4; n++ {
		asked = nil
		code, out := turn(n)
		checkReply(t, code, out, 403, "violation of Terms of Service")
		if !slices.Equal(asked, []string{"u1@example.com"}) || *askedUsage != 0 {
			t.Fatalf("turn %d sent to %v, usage probes %d", n, asked, *askedUsage)
		}
		r := lastRoute(s)
		if len(r.Tries) != 1 || r.Tries[0].Status != 403 || r.Tries[0].Fail != failRestricted || r.Tries[0].Rest != nil {
			t.Fatalf("tries: %+v", r.Tries)
		}
		checkNoAccountPenalty(t, "gemini@u1@example.com", "gemini@u2@example.com")
	}
}

func TestAntigravitySuspensionDoesNotBlockLaterClientTurn(t *testing.T) {
	n, back := 0, false
	s, _ := googleGroupFor(t, []string{"u1@example.com"}, "gemini-3.8-flash", func(w http.ResponseWriter, r *http.Request) {
		n++
		if back {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, sse(`data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"back"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":1}}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, antigravitySuspended)
	})
	turn := func() (int, string) {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gemini/gemini-3.8-flash","stream":false,"messages":[{"role":"user","content":"hi"}]}`)))
		return rec.Code, rec.Body.String()
	}
	if code, out := turn(); code != 403 || !strings.Contains(out, "violation of Terms of Service") || n != 1 {
		t.Fatalf("%d after %d: %s", code, n, out)
	}
	checkNoAccountPenalty(t, "gemini@u1@example.com")
	back = true
	if code, out := turn(); n != 2 || code != 200 || !strings.Contains(out, "back") {
		t.Fatalf("after the appeal: %d %s", code, out)
	}
}

// Only Google's suspension of a Google sign-in is read so, the built-in's or
// a Google plugin's: another 403 from Antigravity, and the same words from a
// key's relay or another plugin, fail as before.
func TestAntigravitySuspendedIsGooglesAlone(t *testing.T) {
	gem := candidate{p: provider.Provider{ID: "gemini", Account: &provider.Account{Agent: "gemini", User: "u"}}}
	key := candidate{p: provider.Provider{ID: "relay", Key: "k"}}
	// the community plugins that sign in to Google (plugins#1148), and
	// another plugin, whose same words are its own
	agPlugin := candidate{p: provider.PluginForTest("antigravity", "antigravity")}
	agy := candidate{p: provider.PluginForTest("agy-cli", "agy-cli")}
	tui := candidate{p: provider.PluginForTest("agy-tui", "agy-tui")}
	// agy-tui's refusal, byte for byte (its refused(ACCOUNT_DISABLED_REFUSED))
	tuiSaid := `{"type":"error","error":{"type":"permission_error","message":"agy-tui: Google has disabled this account's access to Antigravity for violating the Terms of Service (HTTP 403: \"This service has been disabled in this account for violation of Terms of Service\"). Submit an appeal with Google before using this account again."}}`
	other := candidate{p: provider.PluginForTest("kiro", "kiro")}
	said := "Antigravity: This service has been disabled in this account for violation of Terms of Service. Please submit an appeal to continue using this product."
	for _, c := range []struct {
		c      candidate
		status int
		body   string
		want   string
	}{
		{gem, 403, said, failRestricted},
		{gem, 403, antigravitySuspended, failRestricted},
		{gem, 403, `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`, failOther},
		{gem, 400, antigravitySuspended, failOther},
		{key, 403, antigravitySuspended, failOther},
		{agPlugin, 403, antigravitySuspended, failRestricted},
		{agy, 403, said, failRestricted},
		{tui, 403, tuiSaid, failRestricted},
		{candidate{p: provider.PluginForTest("local-cli", provider.AgyCLIID)}, 403, said, failRestricted},
		{candidate{p: provider.PluginForTest("local-tui", provider.AgyTUIID)}, 403, tuiSaid, failRestricted},
		{candidate{p: provider.PluginForTest(provider.AgyCLIID, "other")}, 403, said, failOther},
		{agPlugin, 403, `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`, failOther},
		{agPlugin, 400, antigravitySuspended, failOther},
		{other, 403, antigravitySuspended, failOther},
	} {
		text := readError([]byte(c.body))
		if got := text.failureOf(&c.c, c.status); got != c.want {
			t.Errorf("%s %d %s: %s, want %s", c.c.p.ID, c.status, c.body, got, c.want)
		}
	}
}

func TestAntigravityDisabledReturns403EveryTime(t *testing.T) {
	var asked []string
	s, _ := googleGroupFor(t, []string{"u1@example.com", "u2@example.com"}, "gemini-3.8-flash", func(w http.ResponseWriter, r *http.Request) {
		who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		asked = append(asked, who)
		if who == "u1@example.com" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, antigravitySuspended)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"from u2"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":3}}}`))
	})
	turn := func() int {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gemini/gemini-3.8-flash","stream":false,"messages":[{"role":"user","content":"hi"}]}`)))
		return rec.Code
	}
	const key = "gemini@u1@example.com"
	if code := turn(); code != 403 || !slices.Equal(asked, []string{"u1@example.com"}) {
		t.Fatalf("the turn: %d, asked %v", code, asked)
	}
	checkNoAccountPenalty(t, key)
	asked = nil
	if code := turn(); code != 403 || !slices.Equal(asked, []string{"u1@example.com"}) {
		t.Fatalf("next request: %d, asked %v", code, asked)
	}
	checkNoAccountPenalty(t, key)
}
