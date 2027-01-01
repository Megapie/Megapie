package provider

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/testenv"
)

func TestPluginCardActionUsesItsAccount(t *testing.T) {
	bun := testenv.Bun(t)
	home := claudeHome(t)
	t.Setenv("MAGPIE_BUN", bun)
	t.Setenv("FAKE_ACTIONS", filepath.Join(home, "actions"))
	t.Cleanup(plugin.Settle)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	for _, team := range []string{"a", "full"} {
		st, err := StartPluginSignIn("fakeco", 1, map[string]string{"where": "work", "team": team})
		if err != nil {
			t.Fatal(err)
		}
		if err := SubmitSignInCallback(st.ID, "good"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{}
	for _, l := range pluginLogins(mustPlugin(t)) {
		keys[l.User] = l.acct.Key
	}
	if keys["a@fake"] == "" || keys["full@fake"] == "" {
		t.Fatalf("the accounts: %v", keys)
	}

	was := pluginAccountAction
	t.Cleanup(func() { pluginAccountAction = was })
	var calls []string
	pluginAccountAction = func(ctx context.Context, provider, account, id string) (plugin.ActionResult, error) {
		calls = append(calls, account)
		return plugin.ActionResult{Message: "done"}, nil
	}
	press := func(user, key string) {
		t.Helper()
		calls = nil
		if _, err := RunPluginAction(ctx, "fakeco", user, "top-up"); err != nil {
			t.Fatalf("%s: %v", user, err)
		}
		if len(calls) != 1 || calls[0] != key {
			t.Fatalf("%s: got %v, want only %q", user, calls, key)
		}
	}
	press("a@fake", keys["a@fake"])
	press("Full@Fake", keys["full@fake"])
	// the plugin's own name for a@fake on its card
	notePluginCardKey(PluginID("fakeco"), "Team A owner", keys["a@fake"])
	t.Cleanup(func() {
		pluginCardKeys.Lock()
		delete(pluginCardKeys.m, PluginID("fakeco")+"\x00team a owner")
		pluginCardKeys.Unlock()
	})
	press("Team A owner", keys["a@fake"])
}
