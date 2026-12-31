//go:build !windows

package provider

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/testenv"
)

// keychainStore is a `security` that keeps each service's item in a file of
// the folder it answers, and can't be asked while a file "locked" is there.
func keychainStore(t *testing.T) string {
	t.Helper()
	bin, store := t.TempDir(), t.TempDir()
	testenv.Program(t, filepath.Join(bin, "security"), `#!/bin/sh
[ -e '`+store+`/locked' ] && exit 36
[ "$1" = -i ] && { read -r l; eval "set -- $l"; }
cmd=$1; shift; s=; w=
while [ $# -gt 0 ]; do case "$1" in -s) s=$2; shift;; -a) shift;; -w) [ $# -gt 1 ] && { w=$2; shift; };; esac; shift; done
f="`+store+`/$s"
case $cmd in
find-generic-password) [ -f "$f" ] || exit 44; cat "$f";;
add-generic-password) printf %s "$w" > "$f";;
delete-generic-password) [ -f "$f" ] || exit 44; rm "$f";;
*) exit 1;;
esac
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	claudeKeychain = true // isolate puts it back
	return store
}

// A saved Claude account stays signed in as Config gets MegaPie's name:
// Claude Code on a Mac keeps its sign-in in the keychain, in an item it
// names for the path of the account's folder.
func TestRenameKeepsClaudeAccounts(t *testing.T) {
	const user = "side@example.com"
	signIn := func(access, refresh string) map[string]any {
		return map[string]any{"claudeAiOauth": map[string]any{"accessToken": access, "refreshToken": refresh, "expiresAt": time.Now().Add(time.Hour).UnixMilli(), "subscriptionType": "max"}}
	}
	setUp := func(t *testing.T) (config, store string) {
		home := claudeHome(t)
		noAnthropic(t)
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		t.Setenv("USER", "tester")
		config = filepath.Join(home, ".config")
		if err := os.MkdirAll(filepath.Join(config, "magpie"), 0o700); err != nil {
			t.Fatal(err)
		}
		claudeSignIn(t, home, time.Now().Add(time.Hour))
		writeFile(t, loginsPath(), []savedLogin{{Agent: "claude", User: user, On: true, Plan: "max", Seen: time.Now().Add(-time.Hour),
			Auth: mustJSONRaw(t, signIn("side-access", "side-refresh"))}})
		store = keychainStore(t)
		dir, err := claudeSavedDir(user)
		if err != nil {
			t.Fatal(err)
		}
		// Claude Code ran there: it renewed the sign-in, into the keychain,
		// and emptied the file
		writeFile(t, filepath.Join(store, claudeDirService(dir)), signIn("side-access-2", "side-refresh-2"))
		writeFile(t, filepath.Join(dir, ".credentials.json"), signIn("", ""))
		return config, store
	}
	// the account runs on the sign-in Claude Code renewed, its one item left
	check := func(t *testing.T, store, name string) {
		t.Helper()
		forgetAccountCaches()
		dir, err := claudeSavedDir(user)
		if err != nil {
			t.Fatalf("signed out: %v", err)
		}
		if got := filepath.Base(filepath.Dir(filepath.Dir(dir))); got != name {
			t.Errorf("it runs in %s", dir)
		}
		if c, _ := readClaudeDir(dir); c.OAuth.RefreshToken != "side-refresh-2" {
			t.Errorf("Claude Code is given %q", c.OAuth.RefreshToken)
		}
		if es, _ := os.ReadDir(store); len(es) != 1 {
			t.Errorf("items left: %v", es)
		}
	}

	t.Run("renamed", func(t *testing.T) {
		_, store := setUp(t)
		if err := appdir.Rename(CarryClaudeAccounts); err != nil {
			t.Fatal(err)
		}
		check(t, store, "megapie")
	})
	t.Run("empty destination", func(t *testing.T) {
		home := claudeHome(t)
		noAnthropic(t)
		store := keychainStore(t)
		old := filepath.Join(home, ".config", "magpie")
		dest := filepath.Join(home, ".config", "megapie")
		if err := os.MkdirAll(dest, 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(old, "settings.json"), map[string]bool{"redact": true})
		dir := filepath.Join(old, "claude-accounts", "side")
		writeFile(t, filepath.Join(dir, ".credentials.json"), signIn("", ""))
		writeFile(t, filepath.Join(store, claudeDirService(dir)), signIn("renewed", "latest"))
		if err := appdir.AskRename(); err != nil {
			t.Fatal(err)
		}
		if err := appdir.RenamePending(CarryClaudeAccounts); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(filepath.Join(dest, "settings.json.before-megapie")); err != nil || string(b) != `{"redact":true}` {
			t.Errorf("original settings: %q, %v", b, err)
		}
		if c, ok := readClaudeDir(filepath.Join(dest, "claude-accounts", "side")); !ok || c.OAuth.RefreshToken != "latest" {
			t.Error("Claude Code lost the renewed sign-in")
		}
	})
	t.Run("the keychain can't be read", func(t *testing.T) {
		_, store := setUp(t)
		locked := filepath.Join(store, "locked")
		if err := os.WriteFile(locked, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := appdir.Rename(CarryClaudeAccounts); err == nil {
			t.Fatal("renamed")
		}
		if r := appdir.RenameDue(); r == nil || r.Error == "" {
			t.Errorf("said %+v", r)
		}
		os.Remove(locked)
		check(t, store, "magpie")
	})
	t.Run("the folder can't be renamed", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes anywhere")
		}
		config, store := setUp(t)
		if err := os.Chmod(config, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(config, 0o700) })
		if err := appdir.Rename(CarryClaudeAccounts); err == nil {
			t.Fatal("renamed")
		}
		check(t, store, "magpie")
	})
}
