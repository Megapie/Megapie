package provider

import (
	"context"
	"encoding/json"

	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

func TestPublicAndSignedInPluginsListed(t *testing.T) {
	claudeHome(t)
	t.Setenv("MAGPIE_BUN", "") // nothing here runs a plugin
	write := func(name string, v any) {
		t.Helper()
		b, _ := json.Marshal(v)
		os.MkdirAll(settings.Dir(), 0o700)
		if err := os.WriteFile(filepath.Join(settings.Dir(), name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	zen, acme := "@magpie-community/opencode-zen-free-auth", "@example/opencode-acme-auth"
	write("plugins.json", map[string]any{"plugins": []map[string]any{{"spec": zen}, {"spec": acme}}})
	write("plugin-auth.json", map[string]map[string]any{
		"opencode-zen-free": {"type": "api", "key": "public"},
		"acme":              {"type": "api", "key": "sk-acme-1234"},
	})
	models := []plugin.Model{{ID: "big-pickle", Name: "Big Pickle", Free: true}}
	plugin.UseCached([]plugin.Provider{
		{ID: "opencode-zen-free", Spec: zen, Name: "OpenCode Zen Free", Single: true,
			Methods:  []plugin.Method{{Type: "api", Label: "Zen 免费访问", Keyless: true}},
			Accounts: []plugin.Account{{Key: "opencode-zen-free", Type: "api"}},
			Models:   models},
		// keyless one way, a browser the other: an account of the user's
		{ID: "acme", Spec: acme, Name: "Acme",
			Methods:  []plugin.Method{{Type: "api", Label: "API key", Keyless: true}, {Type: "oauth", Label: "Browser"}},
			Accounts: []plugin.Account{{Key: "acme", Type: "api"}},
			Models:   models},
	})
	t.Cleanup(func() { plugin.UseCached(nil) })

	listed := func() map[string]Provider {
		out := map[string]Provider{}
		for _, p := range All() {
			out[p.ID] = p
		}
		return out
	}
	got := listed()
	zp, private := got["opencode-zen-free"], got["acme"]
	if !zp.IsPlugin() || !private.IsPlugin() {
		t.Fatalf("missing plugin: %v", got)
	}
	if zp.Name != "OpenCode Zen Free" || !zp.Account.Lists("big-pickle") {
		t.Errorf("Zen Free as listed: %q, lists big-pickle %v", zp.Name, zp.Account.Lists("big-pickle"))
	}
	if p, err := Find("opencode-zen-free"); err != nil || !p.IsPlugin() {
		t.Errorf("Find(opencode-zen-free) = %+v, %v", p, err)
	}
	req, _ := http.NewRequest("POST", "http://127.0.0.1/v1/chat/completions", nil)
	if err := zp.Sign(context.Background(), req, Chat, nil); err != nil {
		t.Errorf("Zen Free not served: %v", err)
	}
}
