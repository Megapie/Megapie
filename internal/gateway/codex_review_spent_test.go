package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Codex's auto-review of an approval, as codex-rs's guardian sends it: on
// its reviewer model, codex-auto-review, whatever the conversation is on,
// under x-openai-subagent: guardian and x-codex-guardian: reviewer.
const reviewTurn = `{"model":"codex-auto-review","stream":true,"input":"review this approval"}`

// reviewOn posts body to s's Codex route as Codex's guardian does (guardian
// true) or as one of the conversation's own turns.
func reviewOn(s *Server, body string, guardian bool) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	req.Header.Set("chatgpt-account-id", "acct-1")
	if guardian {
		req.Header.Set("x-openai-subagent", "guardian")
		req.Header.Set("x-codex-guardian", "reviewer")
	}
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestCodexReviewSpentNowhereElseRelayed(t *testing.T) {
	b := &spentBackend{refuse: codexSpent[0].refuse}
	spentAccount(t, b, false)
	a := &scripted{replies: []reply{{200, "", chatSSEReply("never")}}}
	scriptedOn(t, "a", provider.Chat, a)
	rec := reviewOn(New(), reviewTurn, true)
	if rec.Code != 429 || !strings.Contains(rec.Body.String(), "usage_limit_reached") || b.n.Load() != 1 || a.n != 0 {
		t.Fatalf("%d %q, ChatGPT asked %d, a %d", rec.Code, rec.Body.String(), b.n.Load(), a.n)
	}
}

func TestCodexHeldTurnFollowsTheGroup(t *testing.T) {
	for _, x := range codexSpent[:2] {
		t.Run(x.name, func(t *testing.T) {
			b := &spentBackend{refuse: x.refuse}
			spentAccount(t, b, false)
			a := &scripted{replies: []reply{{200, "", chatSSEReply("from the group")}}}
			scriptedOn(t, "a", provider.Chat, a)
			if err := provider.SaveGroup(provider.Group{Name: "G", Members: []string{"codex/gpt-5.5", "a/m"}}); err != nil {
				t.Fatal(err)
			}
			s := New()
			for i := 0; i < 2; i++ {
				rec := reviewOn(s, oneAccountTurn, false)
				if rec.Code != 200 || !strings.Contains(rec.Body.String(), "from the group") {
					t.Fatalf("request %d: %d %q", i, rec.Code, rec.Body.String())
				}
			}
			if b.n.Load() != 1 || a.n != 2 {
				t.Fatalf("ChatGPT asked %d times, the group's API %d", b.n.Load(), a.n)
			}
		})
	}
}
