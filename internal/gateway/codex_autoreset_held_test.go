package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCodexAutoResetAccountWithNoResetHeld(t *testing.T) {
	const turn = `"messages":[{"role":"user","content":"ping"}]`
	doors := map[string][2]string{
		"responses": {"/v1/responses", `{"model":"codex/gpt-5.5","input":"ping"}`},
		"chat":      {"/v1/chat/completions", `{"model":"codex/gpt-5.5",` + turn + `}`},
		"chat s":    {"/v1/chat/completions", `{"model":"codex/gpt-5.5","stream":true,` + turn + `}`},
		"messages":  {"/v1/messages", `{"model":"codex/gpt-5.5","max_tokens":50,` + turn + `}`},
		"codex":     {CodexPath + "/responses", `{"model":"gpt-5.5","stream":true,"input":"ping"}`},
	}
	for _, why := range []string{"none held", "waits for the week"} {
		for dn, door := range doors {
			t.Run(why+"/"+dn, func(t *testing.T) {
				codexSignedIn(t)
				b := newResetBackend(t, "acct-1")
				if err := provider.SetCodexAutoResetCase("me@example.com", provider.ResetCaseWeek, true); err != nil {
					t.Fatal(err)
				}
				if why == "none held" {
					b.held["acct-1"] = 0
				} else if err := provider.SetCodexResetWait(72); err != nil {
					t.Fatal(err)
				}
				srv := New()
				for i := range 4 {
					rec := httptest.NewRecorder()
					req := httptest.NewRequest("POST", door[0], strings.NewReader(door[1]))
					req.Header.Set("User-Agent", "Go-http-client/1.1")
					if door[0] == CodexPath+"/responses" {
						req.Header.Set("Authorization", "Bearer chatgpt-token")
						req.Header.Set("chatgpt-account-id", "acct-1")
					} else if strings.HasSuffix(door[0], "/messages") {
						req.Header.Set("anthropic-version", "2023-06-01")
					}
					srv.Handler().ServeHTTP(rec, req)
					if rec.Code != 429 || !strings.Contains(rec.Body.String(), "usage limit") {
						t.Fatalf("request %d: %d %.300s", i+1, rec.Code, rec.Body.String())
					}
					if rec.Header().Get("Retry-After") != "" {
						t.Fatalf("invented retry time: %q", rec.Header().Get("Retry-After"))
					}
				}
				if tried, spent := b.seen(); tried != "acct-1,acct-1,acct-1,acct-1" || spent != "" {
					t.Fatalf("four calls tried %q, spent %q", tried, spent)
				}
			})
		}
	}
}

func TestCodexAutoResetDoesNotReplayDirectCalls(t *testing.T) {
	for dn, door := range map[string][2]string{
		"responses": {"/v1/responses", `{"model":"codex/gpt-5.5","input":"ping"}`},
		"chat":      {"/v1/chat/completions", `{"model":"codex/gpt-5.5","messages":[{"role":"user","content":"ping"}]}`},
	} {
		t.Run(dn, func(t *testing.T) {
			codexSignedIn(t)
			b := newResetBackend(t, "acct-1")
			srv := New()
			post := func() (int, string) {
				rec := httptest.NewRecorder()
				srv.Handler().ServeHTTP(rec, httptest.NewRequest("POST", door[0], strings.NewReader(door[1])))
				return rec.Code, rec.Body.String()
			}
			if code, body := post(); code != 429 {
				t.Fatalf("first: %d %.300s", code, body)
			}
			if code, body := post(); code != 429 {
				t.Fatalf("held: %d %.300s", code, body)
			}
			if tried, _ := b.seen(); tried != "acct-1,acct-1" {
				t.Fatalf("tried %q", tried)
			}
			if err := provider.SetCodexAutoResetCase("me@example.com", provider.ResetCaseWeek, true); err != nil {
				t.Fatal(err)
			}
			if code, body := post(); code != 429 || !strings.Contains(body, "usage limit") {
				t.Fatalf("after: %d %.300s", code, body)
			}
			if tried, spent := b.seen(); tried != "acct-1,acct-1,acct-1" || spent != "" {
				t.Fatalf("tried %q, spent %q", tried, spent)
			}
			if got := resetsTraced(srv); len(got) != 0 {
				t.Fatalf("spent a reset: %v", got)
			}
		})
	}
}
