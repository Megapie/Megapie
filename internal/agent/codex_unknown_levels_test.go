package agent

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCodexCatalogDoesNotInventUnknownModelLevels(t *testing.T) {
	home := syncHome(t)
	if err := provider.Save(provider.Provider{ID: "xjai", Name: "XJAI", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"model-code", "model-work", "model-test"}}); err != nil {
		t.Fatal(err)
	}
	cx := codex(home)
	if err := cx.Fields[0].Set("xjai/model-test"); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Models []struct {
			Slug    string  `json:"slug"`
			Default *string `json:"default_reasoning_level"`
			Levels  []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	raw := readFile(filepath.Join(home, ".codex", "megapie-models.json"))
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	seen := 0
	for _, m := range got.Models {
		if m.Slug != "xjai/model-code" && m.Slug != "xjai/model-work" && m.Slug != "xjai/model-test" {
			continue
		}
		seen++
		var ls []string
		for _, l := range m.Levels {
			ls = append(ls, l.Effort)
		}
		if len(ls) != 0 || m.Default != nil {
			t.Errorf("%s offers %v (default %v), want none", m.Slug, ls, m.Default)
		}
	}
	if seen != 3 {
		t.Errorf("%d of XJAI's models in megapie-models.json: %s", seen, raw)
	}
	if opts := codexEfforts(magpieModels("codex"), "xjai/model-test"); len(opts) != 1 || opts[0].Value != "" {
		t.Errorf("effort control: %+v", opts)
	}
}
