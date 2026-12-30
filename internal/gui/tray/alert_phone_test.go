package tray

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func TestAlertsCutAPhoneNumber(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	if err := os.MkdirAll(filepath.Dir(provider.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provider.Path(), []byte(`{"providers":[{"id":"workbuddy","accountNames":{"13700137000":"13900139000 (work)"}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	provider.Changed()
	t.Cleanup(provider.Changed)
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	at := now.Add(30 * time.Hour)
	signIn := func(a provider.SignInAlert) func(string) string {
		return func(user string) string {
			a.Provider, a.Name, a.User = "workbuddy", "WorkBuddy", user
			title, body := signInText("zh", a, now)
			return title + "\n" + body
		}
	}
	for _, c := range []struct {
		name string
		text func(user string) string
	}{
		{"signed out", signIn(provider.SignInAlert{Kind: "lapsed"})},
		{"sign-in ending", signIn(provider.SignInAlert{Kind: "ending", EndsAt: &at})},
	} {
		t.Run(c.name, func(t *testing.T) {
			for user, want := range map[string]string{
				"13812345678":     "138…78",
				"13700137000":     "13900139000 (work)",
				"ann@example.com": "ann@example.com",
			} {
				if got := c.text(user); !strings.Contains(got, "WorkBuddy · "+want) {
					t.Errorf("%s: %q, want %q named", user, got, want)
				}
			}
			if got := c.text("13812345678"); strings.Contains(got, "1234567") {
				t.Errorf("the number whole: %q", got)
			}
		})
	}
}
