package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/provider"
)

func TestCodexDesktopEfforts(t *testing.T) {
	setup := func(t *testing.T, config string) (string, func() string) {
		home, read := codexHome(t, "", config)
		os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o755)
		os.WriteFile(catalog.CachePath(), []byte(`{
		  "zai":{"models":{"glm-5.3-flash":{"id":"glm-5.3-flash","limit":{"context":200000},"reasoning_options":[{"type":"effort","values":["low","high","max","turbo"]}]}}}}`), 0o644)
		catalog.Reset()
		t.Cleanup(catalog.Reset)
		if err := provider.Save(provider.Provider{ID: "volc", Name: "Volc", Key: "k", Chat: "http://127.0.0.1:1/api/v3",
			Models: []string{"glm-5.3-flash"}}); err != nil {
			t.Fatal(err)
		}
		return home, read
	}

	t.Run("unset", func(t *testing.T) {
		home, read := setup(t, "# mine\n")
		if err := codex(home).Fields[0].Set("volc/glm-5.3-flash"); err != nil {
			t.Fatal(err)
		}
		cfg := read()
		if strings.Contains(cfg, "enabled-reasoning-efforts") ||
			!strings.Contains(cfg, "# mine") || strings.Contains(cfg, "turbo") {
			t.Fatalf("config:\n%s", cfg)
		}
	})

	t.Run("user's own", func(t *testing.T) {
		home, read := setup(t, "[desktop]\n# the ones I use\nenabled-reasoning-efforts = [\"high\", \"low\"] # mine\nother = 1\n")
		if err := codex(home).Fields[0].Set("volc/glm-5.3-flash"); err != nil {
			t.Fatal(err)
		}
		cfg := read()
		if !strings.Contains(cfg, "# the ones I use\nenabled-reasoning-efforts = [\"high\", \"low\"] # mine\nother = 1\n") {
			t.Fatalf("config:\n%s", cfg)
		}
	})

	t.Run("not routed", func(t *testing.T) {
		home, read := setup(t, "")
		if err := codex(home).Fields[0].Set("gpt-5.5"); err != nil {
			t.Fatal(err)
		}
		if cfg := read(); strings.Contains(cfg, "desktop") {
			t.Fatalf("config:\n%s", cfg)
		}
	})

	t.Run("inline desktop", func(t *testing.T) {
		home, read := setup(t, "desktop = { theme = \"dark\" }\n")
		if err := codex(home).Fields[0].Set("volc/glm-5.3-flash"); err != nil {
			t.Fatal(err)
		}
		if cfg := read(); strings.Contains(cfg, "[desktop]") || !strings.Contains(cfg, "desktop = { theme = \"dark\" }") {
			t.Fatalf("config:\n%s", cfg)
		}
	})
}

func TestCodexSyncLeavesDesktopEffortsAlone(t *testing.T) {
	home, read := codexHome(t, "", "")
	os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o755)
	os.WriteFile(catalog.CachePath(), []byte(`{
	  "zai":{"models":{"glm-5.3":{"id":"glm-5.3","reasoning_options":[{"type":"effort","values":["low","high","max"]}]},
	                   "glm-4.5-air":{"id":"glm-4.5-air"}}},
	  "deepseek":{"models":{"deepseek-v4":{"id":"deepseek-v4","reasoning_options":[{"type":"effort","values":["high","max"]}]}}}}`), 0o644)
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	if err := provider.Save(provider.Provider{ID: "volc", Name: "Volc", Key: "k", Chat: "http://127.0.0.1:1/api/v3",
		Models: []string{"glm-4.5-air"}}); err != nil {
		t.Fatal(err)
	}
	cx := codex(home)
	if err := cx.Fields[0].Set("volc/glm-4.5-air"); err != nil {
		t.Fatal(err)
	}
	if cfg := read(); strings.Contains(cfg, `"max"`) {
		t.Fatalf("max enabled with no model taking it:\n%s", cfg)
	}
	// the app's own pick, written to config.toml as Codex writes it
	path := filepath.Join(home, ".codex", "config.toml")
	if err := edit.SetTOMLTop(path, edit.KV{Path: "model", Value: "gpt-5.5"}); err != nil {
		t.Fatal(err)
	}
	// the group comes to take high and max: its members are added
	if err := provider.Save(provider.Provider{ID: "volc", Name: "Volc", Key: "k", Chat: "http://127.0.0.1:1/api/v3",
		Models: []string{"glm-4.5-air", "glm-5.3", "deepseek-v4"}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{ID: "normal", Name: "普通性能", Members: []string{"volc/glm-5.3", "volc/deepseek-v4"}}); err != nil {
		t.Fatal(err)
	}
	if e := catalog.Efforts(magpieModels("codex"), "group/normal"); strings.Join(e, ",") != "high,max" {
		t.Fatalf("group levels %v", e)
	}
	if err := cx.Sync(); err != nil {
		t.Fatal(err)
	}
	cfg := read()
	if strings.Contains(cfg, "enabled-reasoning-efforts") {
		t.Fatalf("rewrote the desktop picker:\n%s", cfg)
	}
	if !strings.Contains(cfg, `model = "gpt-5.5"`) {
		t.Fatalf("the app's pick changed:\n%s", cfg)
	}
}
