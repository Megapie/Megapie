package provider

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/settings"
)

func TestCodexLevelsComeFromModelMetadata(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	s := settings.Load()
	p := Provider{ID: "relay", Responses: "http://127.0.0.1:1/v1"}
	for _, levels := range [][]string{{"low", "high", "max"}, {"low", "max", "ultra", "persistent"}} {
		in := catalog.Model{ID: "gpt-6.3-astra", Efforts: levels}
		if got := entryFor(p, in, &s).Efforts; !slices.Equal(got, levels) {
			t.Errorf("picker offers %v for %v", got, levels)
		}
		if got := EffortsOf(in); !slices.Equal(got, levels) {
			t.Errorf("editor offers %v for %v", got, levels)
		}
	}
}
