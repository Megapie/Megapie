package agent

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/codexcat"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

func TestCodexPluginLeavesSubagentsToClient(t *testing.T) {
	home := syncHome(t)
	t.Setenv("MAGPIE_BUN", testenv.Bun(t))
	provider.ForgetAccounts()
	t.Cleanup(provider.ForgetAccounts)
	t.Cleanup(plugin.Settle)
	path := filepath.Join(home, "demo", "index.js")
	writeFile(t, path, `export default async () => ({
  auth: { provider: "demo", methods: [{ type: "api", label: "Key" }] },
  config(cfg) {
    cfg.provider.demo = {
      npm: "@ai-sdk/openai", api: "http://127.0.0.1:1/v1",
      models: { static: { reasoning: true, variants: { high: {} }, multiAgentVersion: "v1" } }
    }
  },
  provider: {
    id: "demo",
    models(p) {
      const model = { capabilities: { reasoning: true }, variants: { high: {}, ultra: {} } }
      return {
        ...p.models,
        dynamic: { ...model, multiAgentVersion: "v1" },
        plain: model,
        invalid: { ...model, multiAgentVersion: ["v1"] }
      }
    }
  }
})`)
	ctx := t.Context()
	if _, err := plugin.Add(ctx, path); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.APIKey(ctx, "demo", 0, nil, "test", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	if err := codex(home).Fields[0].Set("demo/dynamic"); err != nil {
		t.Fatal(err)
	}
	check := func(source string, raw []byte) {
		t.Helper()
		var list struct {
			Models []struct {
				Slug    string          `json:"slug"`
				Version json.RawMessage `json:"multi_agent_version"`
			}
		}
		if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatal(err)
		}
		got := map[string]json.RawMessage{}
		for _, m := range list.Models {
			got[m.Slug] = m.Version
		}
		for _, id := range []string{"demo/static", "demo/dynamic", "demo/plain", "demo/invalid"} {
			if v, found := got[id]; !found || v != nil {
				t.Errorf("%s: %s missing or has a multi-agent override: %v", source, id, got)
			}
		}
	}
	check("disk", []byte(readFile(filepath.Join(home, ".codex", "megapie-models.json"))))
	t3 := filepath.Join(home, "settings.json")
	if err := t3CodexCatalogPut(t3); err != nil {
		t.Fatal(err)
	}
	check("T3 Code", []byte(readFile(t3CodexCatalog(t3))))
	shown, _ := provider.CatalogFor("codex")
	check("gateway", codexcat.Catalog(provider.CodexCatalog(shown)))
}
