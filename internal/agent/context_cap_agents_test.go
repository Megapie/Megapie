package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func TestAgentsIgnoreRetiredGlobalContextCap(t *testing.T) {
	home, _ := codexHome(t, "", "")
	managed := claudeManaged
	claudeManaged = func() string { return filepath.Join(home, "managed-settings.json") }
	t.Cleanup(func() { claudeManaged = managed })
	startAlma(t)
	startShelley(t)
	os.MkdirAll(filepath.Join(home, ".hanako", "agents", "hana"), 0o755)
	os.WriteFile(filepath.Join(home, ".hanako", "agents", "hana", "config.yaml"), []byte("agent:\n  name: Hana\n"), 0o644)
	// Pi Roam, once it has started a Pi
	piRoamAdd(t, home, "default", "")
	if err := provider.Save(provider.Provider{ID: "v", Name: "V", Chat: "https://example.test/v1", Key: "k",
		Models: []string{"big", "plain-model-of-no-window"}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("v", "https://example.test/v1", []catalog.Model{{ID: "big", Context: 987654}, {ID: "plain-model-of-no-window"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(settings.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.Path(), []byte(`{"contextCap":99999,"contextCapAll":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	catalog.Touched()
	for _, a := range All() {
		if a.Launch != nil || a.Native != nil || len(a.Fields) == 0 {
			continue
		}
		t.Run(a.ID, func(t *testing.T) {
			if _, err := a.ConnectHow(); err != nil {
				t.Skip("can't be connected here:", err)
			}
			if !a.Wired() {
				t.Skip("not wired by Connect here")
			}
			SyncCatalog()
			for p, b := range agentFiles(t, home) {
				if strings.Contains(b, "99999") {
					t.Errorf("%s still writes the retired window", p)
				}
			}
		})
	}
}
