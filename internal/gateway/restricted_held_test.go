package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// agyTurn sends one chat turn for an Antigravity model to s.
func agyTurn(s *Server) (int, string) {
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gemini/gemini-3.8-flash","stream":false,"messages":[{"role":"user","content":"hi"}]}`)))
	return rec.Code, rec.Body.String()
}

func TestSuspendedAccountsReturnEachRefusalOnce(t *testing.T) {
	var asked []string
	s, _ := googleGroupFor(t, []string{"u1@example.com", "u2@example.com"}, "gemini-3.8-flash", func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, antigravitySuspended)
	})
	for turn := 1; turn <= 6; turn++ {
		asked = nil
		code, out := agyTurn(s)
		checkReply(t, code, out, 403, "violation of Terms of Service")
		if !slices.Equal(asked, []string{"u1@example.com"}) {
			t.Fatalf("turn %d: %v", turn, asked)
		}
		if tr := lastRoute(s).Tries; len(tr) != 1 || tr[0].Fail != failRestricted || tr[0].Rest != nil {
			t.Fatalf("turn %d: %+v", turn, tr)
		}
		checkNoAccountPenalty(t, "gemini@u1@example.com", "gemini@u2@example.com")
	}
}

func TestRestrictedLoneAccountReturnsEachRefusalOnce(t *testing.T) {
	codexSignedIn(t)
	var tried []string
	chatgptRefusing(t, &tried, riskBlocked)
	s := New()
	for n := 1; n <= 3; n++ {
		tried = nil
		code, body := postAs(t, s, "", `{"model":"codex/gpt-5.5","messages":[{"role":"user","content":"hi"}]}`)
		checkNoAccountPenalty(t, "codex@me@example.com")
		if code != http.StatusForbidden || !strings.Contains(body, provider.ZCodeRestrictedHint) || strings.Join(tried, ",") != "acct-1" {
			t.Fatalf("request %d: %d %s; asked %v", n, code, body, tried)
		}
	}
}

// A refusal of the request's content is not the account's: it rests
// nobody, and the next request asks the same account again.
func TestContentRefusalStillAsksTheAccount(t *testing.T) {
	n := 0
	s, _ := googleGroupFor(t, []string{"u1@example.com"}, "gemini-3.8-flash", func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"code":400,"message":"`+highRiskRefusal+`","status":"INVALID_ARGUMENT"}}`)
	})
	for want := 1; want <= 3; want++ {
		if code, out := agyTurn(s); code < 400 || n != want {
			t.Fatalf("turn %d: %d %s, asked %d times", want, code, out, n)
		}
	}
	if r, ok := restOf("gemini@u1@example.com"); ok {
		t.Fatalf("a content refusal rests the account: %+v", r)
	}
}

func TestSuspendedStrictConversationPassesEachRefusal(t *testing.T) {
	var asked []string
	suspended := false
	s, _ := googleGroupFor(t, []string{"u1@example.com", "u2@example.com"}, "gemini-3.8-flash", func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if suspended {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, antigravitySuspended)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"answered"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":3}}}`))
	})
	p, err := provider.Find("gemini")
	if err != nil {
		t.Fatal(err)
	}
	p.Affinity = provider.AffinityStrict
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	turn := func() (int, string) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gemini/gemini-3.8-flash","stream":false,"messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("x-session-id", "s1")
		s.Handler().ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, out := turn(); code != 200 || len(asked) != 1 {
		t.Fatalf("first turn: %d %s, asked %v", code, out, asked)
	}
	kept := asked[0]
	suspended, asked = true, nil
	if code, out := turn(); code != 403 || !strings.Contains(out, "violation of Terms of Service") || !slices.Equal(asked, []string{kept}) {
		t.Fatalf("suspended turn: %d %s, asked %v", code, out, asked)
	}
	checkNoAccountPenalty(t, "gemini@"+kept)
	for n := 3; n <= 5; n++ {
		asked = nil
		code, out := turn()
		if code != 403 || !strings.Contains(out, "violation of Terms of Service") || !slices.Equal(asked, []string{kept}) {
			t.Fatalf("turn %d: %d %s, asked %v", n, code, out, asked)
		}
		checkNoAccountPenalty(t, "gemini@"+kept)
	}
}
