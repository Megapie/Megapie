package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// pluginAccountSettingsFixture is a cached plugin with two invented API
// sign-ins, named as a plugin names them ("API key …57c6"), so the CLI's
// real settings writes run without a plugin host or a vendor.
func pluginAccountSettingsFixture(t *testing.T, secondName string) *provider.Provider {
	t.Helper()
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	spec := filepath.Join(home, "account-settings-plugin")
	dir := filepath.Dir(plugin.AuthPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path string, value any) {
		t.Helper()
		b, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "plugins.json"), map[string]any{
		"plugins": []map[string]string{{"spec": spec}},
	})
	write(plugin.AuthPath(), map[string]any{
		"account-fixture": map[string]string{"type": "api", "key": strings.Repeat("x", 12) + "57c6"},
		"account-fixture#second": map[string]string{
			"type": "api", "key": strings.Repeat("y", 12) + "e0fb", "accountId": secondName,
		},
	})
	plugin.UseCached([]plugin.Provider{{
		ID: "account-fixture", Name: "Account fixture", Spec: spec,
		Models: []plugin.Model{{ID: "small", NPM: "@ai-sdk/openai-compatible"}},
	}})
	t.Cleanup(func() { plugin.UseCached(nil) })
	provider.ForgetAccounts()
	t.Cleanup(provider.ForgetAccounts)
	p, err := provider.Find("account-fixture")
	if err != nil {
		t.Fatal(err)
	}
	if !p.IsPlugin() || len(p.AccountIDs()) != 2 {
		t.Fatal("the fixture did not list two plugin accounts")
	}
	return p
}

func TestPluginAccountSettingsListIDs(t *testing.T) {
	p := pluginAccountSettingsFixture(t, "")
	for _, command := range []string{"account-concurrency", "account-cap", "account-models", "account-weight"} {
		t.Run(command, func(t *testing.T) {
			out, err := said(t, func() error { return providerCmd([]string{"provider", command, p.ID}) })
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range p.AccountIDs() {
				if !strings.Contains(out, a.User+" "+a.ID) {
					t.Errorf("%s did not list the stable ID beside %q: %q", command, a.User, out)
				}
			}
			if strings.Contains(out, strings.Repeat("x", 12)) || strings.Contains(out, strings.Repeat("y", 12)) || strings.Contains(out, "account-fixture#second") {
				t.Fatal("the listing exposed a credential or internal auth slot")
			}
		})
	}
}

// An account's own name goes before another's stable id, as it goes
// before a name the user gave another account: the GUI passes names.
func TestPluginAccountSettingsNameBeforeID(t *testing.T) {
	id := provider.LoginID("account-fixture", "API key …57c6")
	p := pluginAccountSettingsFixture(t, id)
	if _, err := said(t, func() error { return providerCmd([]string{"provider", "account-concurrency", p.ID, id, "2"}) }); err != nil {
		t.Fatal(err)
	}
	p, err := provider.Find(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n, own := p.AccountConcurrencyOf(id); !own || n != 2 {
		t.Errorf("the account named %s has %d, %v", id, n, own)
	}
	if _, own := p.AccountConcurrencyOf("API key …57c6"); own {
		t.Error("the account whose id it is was set instead")
	}
}

func TestPluginAccountSettingsRefuseSharedKeySuffix(t *testing.T) {
	p := pluginAccountSettingsFixture(t, "")
	auth, err := json.Marshal(map[string]any{
		"account-fixture":        map[string]string{"type": "api", "key": strings.Repeat("x", 12) + "57c6"},
		"account-fixture#second": map[string]string{"type": "api", "key": strings.Repeat("y", 12) + "57c6"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plugin.AuthPath(), auth, 0o600); err != nil {
		t.Fatal(err)
	}
	provider.ForgetAccounts()
	for _, command := range []struct {
		name  string
		value string
	}{{"account-concurrency", "2"}, {"account-cap", "70"}, {"account-models", "small"}, {"account-weight", "3"}} {
		args := []string{"provider", command.name, p.ID, "57c6", command.value}
		if _, err := said(t, func() error { return providerCmd(args) }); err == nil {
			t.Errorf("%s guessed an account from a shared key suffix", command.name)
		}
	}
	p, err = provider.Find(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.AccountConcurrency) != 0 || len(p.AccountCaps) != 0 || len(p.AccountModels) != 0 {
		t.Fatal("a shared key suffix changed saved account settings")
	}
}

// A key's secret is no account's name: it changes nothing.
func TestPluginAccountSettingsRefuseCredential(t *testing.T) {
	p := pluginAccountSettingsFixture(t, "")
	before, beforeErr := os.ReadFile(provider.Path())
	if beforeErr != nil && !os.IsNotExist(beforeErr) {
		t.Fatal(beforeErr)
	}
	credential := strings.Repeat("x", 12) + "57c6"
	for _, command := range []string{"account-concurrency", "account-cap", "account-models", "account-weight"} {
		if _, err := said(t, func() error { return providerCmd([]string{"provider", command, p.ID, credential, "2"}) }); err == nil {
			t.Errorf("%s took a key as an account", command)
		}
	}
	after, afterErr := os.ReadFile(provider.Path())
	if afterErr != nil && !os.IsNotExist(afterErr) {
		t.Fatal(afterErr)
	}
	if !bytes.Equal(before, after) || os.IsNotExist(beforeErr) != os.IsNotExist(afterErr) {
		t.Fatal("a key typed as an account changed the settings file")
	}
}
