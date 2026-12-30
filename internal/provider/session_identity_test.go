package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSessionIdentitiesReadOnly(t *testing.T) {
	home := signIn(t)
	path := filepath.Join(home, ".codex", "auth.json")
	before, _ := os.ReadFile(path)
	oldAuth, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{
		"id_token":     fakeJWT(map[string]any{"email": "old@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_account_id": "old-account", "chatgpt_user_id": "old-user"}}),
		"access_token": "secret-access", "refresh_token": "secret-refresh", "account_id": "old-account"}})
	profile := json.RawMessage(`{"accountUuid":"claude-old","organizationUuid":"org-old","emailAddress":"claude-old@example.com"}`)
	if err := writeLogins([]savedLogin{{Agent: "codex", User: "old@example.com", Auth: oldAuth}, {Agent: "claude", User: "claude-old@example.com", Profile: profile}}); err != nil {
		t.Fatal(err)
	}
	ids := CodexSessionIdentities(filepath.Dir(path))
	byID := map[string]CodexSessionIdentity{}
	for _, id := range ids {
		byID[id.AccountID] = id
	}
	if len(ids) != 2 || byID["acct-1"].User != "me@example.com" || byID["old-account"].UserID != "old-user" {
		t.Fatalf("identities %+v", ids)
	}
	if logins := readLogins(); len(logins) != 2 || !slices.ContainsFunc(logins, func(l savedLogin) bool { return l.Agent == "claude" && strings.Contains(string(l.Profile), "org-old") }) {
		t.Fatal("usage identity lookup changed the saved sign-ins")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("identity lookup changed the agent's auth file")
	}
	b, _ := json.Marshal(ids)
	if strings.Contains(string(b), "secret-") {
		t.Fatal("credentials leaked into identity metadata")
	}
}

// Saving the account Codex is signed in to leaves the identities as they
// were, and a saved account that differs from it is still listed.
func TestSessionIdentitiesListTheSavedCurrentAccountOnce(t *testing.T) {
	home := signIn(t)
	codexDir := filepath.Join(home, ".codex")
	before := CodexSessionIdentities(codexDir)
	rememberLogins(true) // saves the Codex account signed in now
	if ls := readLogins(); len(ls) != 1 {
		t.Fatalf("the signed-in account wasn't saved: %d saved logins", len(ls))
	}
	after := CodexSessionIdentities(codexDir)
	if len(before) != 1 || !slices.Equal(after, before) {
		t.Fatalf("saving the signed-in account changed its identities: before %+v, after %+v", before, after)
	}
	// another member of the same workspace is another identity, still listed
	mate, _ := json.Marshal(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{
		"id_token":   fakeJWT(map[string]any{"email": "mate@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_account_id": "acct-1"}}),
		"account_id": "acct-1"}})
	if err := writeLogins(append(readLogins(), savedLogin{Agent: "codex", User: "mate@example.com", Auth: mate})); err != nil {
		t.Fatal(err)
	}
	want := []CodexSessionIdentity{
		{AccountID: "acct-1", User: "mate@example.com", OfficialLogin: true},
		before[0],
	}
	if ids := CodexSessionIdentities(codexDir); !slices.Equal(ids, want) {
		t.Fatalf("workspace members in saved order: got %+v, want %+v", ids, want)
	}
}

func TestOfficialLoginRequiresExplicitAuthenticationMetadata(t *testing.T) {
	for _, mode := range []string{"chatgpt", "", "custom", "apikey"} {
		b, _ := json.Marshal(map[string]any{"auth_mode": mode, "tokens": map[string]string{
			"account_id": "a", "id_token": fakeJWT(map[string]any{"email": "me@example.com", "https://api.openai.com/auth": map[string]string{"chatgpt_user_id": "u"}}),
		}})
		id, ok := codexSessionIdentity(b)
		if mode == "apikey" {
			if ok {
				t.Fatal("API key mode accepted as a login identity")
			}
			continue
		}
		if !ok || id.OfficialLogin != (mode == "chatgpt") {
			t.Fatalf("mode %q: %+v, %v", mode, id, ok)
		}
	}
}
