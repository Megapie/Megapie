package usage

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/sessions"
)

func TestSessionOfficialLoginRequiresMatchedAccount(t *testing.T) {
	r := indexAccounts([]provider.CodexSessionIdentity{
		{AccountID: "a", UserID: "u", User: "codex@example.com", OfficialLogin: true},
		{AccountID: "unknown", UserID: "u", User: "codex@example.com"},
	})
	for _, tc := range []struct {
		name string
		call sessions.Call
		want bool
	}{
		{"custom route does not negate account login", sessions.Call{Agent: "codex", Upstream: "custom", AccountID: "a", UserID: "u"}, true},
		{"different member", sessions.Call{Agent: "codex", Upstream: "openai", AccountID: "a", UserID: "other"}, false},
		{"unknown auth mode", sessions.Call{Agent: "codex", Upstream: "openai", AccountID: "unknown", UserID: "u"}, false},
		{"model and provider alone", sessions.Call{Agent: "codex", Model: "gpt-6-sol", Upstream: "openai"}, false},
		{"Claude Desktop without history", sessions.Call{Agent: "claude-desktop", Session: "matched"}, false},
		{"Claude Code without history", sessions.Call{Agent: "claude", Session: "matched"}, false},
		{"unsupported agent", sessions.Call{Agent: "opencode", Session: "matched", AccountID: "a", UserID: "u"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := r.record(tc.call)
			if got := row.SessionOfficialLogin; got != tc.want {
				t.Fatalf("official=%v, want %v (account=%q)", got, tc.want, row.SessionAccount)
			}
		})
	}
}
