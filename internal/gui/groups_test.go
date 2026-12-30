package gui

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// A provider's keys made for different APIs are separate routing pools, but
// two one-key pools still make one provider a several-key provider
func TestGroupsShowSeveralKeyPools(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := provider.Save(provider.Provider{
		ID: "relay", Name: "Relay", Chat: "https://relay.test/v1", Anthropic: "https://relay.test",
		Key: "sk-chat", KeyProtocol: provider.Chat, Keys: []provider.KeyAccount{{Key: "sk-anthropic", Protocol: provider.Anthropic}},
		Models: []string{"m"},
	}); err != nil {
		t.Fatal(err)
	}

	st := groupsState()
	var pools []poolJSON
	for _, p := range st.Pools {
		if p.Provider == "relay" {
			pools = append(pools, p)
		}
	}
	if len(pools) != 2 || len(pools[0].Who) != 1 || len(pools[1].Who) != 1 {
		t.Fatalf("key pools %v, want two one-key pools", pools)
	}
}

// A pool says which of its accounts go by a name the user gave: "Hide
// accounts" leaves that one to read and hides an account's own (#2462).
func TestGroupsSayWhichAccountsAreNamed(t *testing.T) {
	setupGroupAccounts(t)
	// both on: requests spread over them
	path := filepath.Join(filepath.Dir(provider.Path()), "logins.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.ReplaceAll(b, []byte(`"on":false`), []byte(`"on":true`)), 0o600); err != nil {
		t.Fatal(err)
	}
	provider.ForgetAccounts()
	pool := func() poolJSON {
		t.Helper()
		for _, p := range groupsState().Pools {
			if p.Provider == "codex" {
				return p
			}
		}
		t.Fatal("no pool of the two accounts")
		return poolJSON{}
	}
	if p := pool(); !slices.Equal(p.Who, []string{"Work", "b@example.com"}) || !slices.Equal(p.Own, []bool{true, false}) {
		t.Errorf("accounts %q, named by the user %v", p.Who, p.Own)
	}
	if err := errors.Join(provider.SetAccountName("codex", "a@example.com", ""), provider.SetAccountName("codex", "b@example.com", "Spare")); err != nil {
		t.Fatal(err)
	}
	if p := pool(); !slices.Equal(p.Who, []string{"a@example.com", "Spare"}) || !slices.Equal(p.Own, []bool{false, true}) {
		t.Errorf("renamed: accounts %q, named by the user %v", p.Who, p.Own)
	}
}

func setupGroupAccounts(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CODEX_HOME", "")
	auth := func(user, plan string) map[string]any {
		return map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{"account_id": "acct-" + plan, "refresh_token": "r-" + plan,
			"access_token": groupJWT(map[string]any{"exp": time.Now().Add(time.Hour).Unix()}),
			"id_token":     groupJWT(map[string]any{"email": user, "https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": plan}})}}
	}
	saved, _ := json.Marshal([]map[string]any{
		{"agent": "codex", "user": "a@example.com", "on": true, "seen": time.Now(), "plan": "pro", "auth": auth("a@example.com", "pro")},
		{"agent": "codex", "user": "b@example.com", "on": false, "seen": time.Now(), "plan": "plus", "auth": auth("b@example.com", "plus")},
	})
	if err := errors.Join(os.MkdirAll(filepath.Dir(provider.Path()), 0o700), os.WriteFile(filepath.Join(filepath.Dir(provider.Path()), "logins.json"), saved, 0o600),
		provider.SetAccountName("codex", "a@example.com", "Work")); err != nil {
		t.Fatal(err)
	}
	provider.ForgetAccounts()
	t.Cleanup(provider.ForgetAccounts)
}

func groupJWT(claims map[string]any) string {
	b, _ := json.Marshal(claims)
	return "h." + base64.RawURLEncoding.EncodeToString(b) + ".s"
}
