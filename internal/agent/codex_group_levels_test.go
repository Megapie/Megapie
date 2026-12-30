package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

func TestCodexGroupNamedLevels(t *testing.T) {
	home := t.TempDir()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "APPDATA": filepath.Join(home, "AppData", "Roaming"), "LOCALAPPDATA": filepath.Join(home, "AppData", "Local"),
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"), "XDG_CACHE_HOME": filepath.Join(home, ".cache"), "XDG_DATA_HOME": filepath.Join(home, ".local", "share"), "CLAUDE_CONFIG_DIR": "", "CODEX_HOME": ""} {
		t.Setenv(k, v)
	}
	os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o755)
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	if err := provider.Save(provider.Provider{ID: "oa", Name: "OA", Key: "k", Responses: "http://127.0.0.1:1/v1", Models: []string{"gpt-6.3-astra"}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "mm", Name: "MM", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"minimax-m3"}}); err != nil {
		t.Fatal(err)
	}
	all := []string{"low", "medium", "high", "xhigh", "max"}
	if err := catalog.SaveLive("oa", "http://127.0.0.1:1/v1", []catalog.Model{{ID: "gpt-6.3-astra", Efforts: all, Context: 272000}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("mm", "http://127.0.0.1:1/v1", []catalog.Model{{ID: "minimax-m3", Efforts: all, Context: 200000}}); err != nil {
		t.Fatal(err)
	}
	listed := func(ms []catalog.Model) []string {
		for _, m := range ms {
			if m.ID == "group/r" {
				return m.Efforts
			}
		}
		t.Fatal("group/r not listed")
		return nil
	}
	for _, c := range []struct {
		levels, codex, mcode []string
	}{
		{[]string{"low", "medium", "high"}, []string{"low", "medium", "high"}, []string{"low", "medium", "high"}},
		{[]string{"high", "max"}, []string{"high", "max"}, []string{"high", "max"}},
		{nil, all, all},
	} {
		if err := provider.SaveGroup(provider.Group{ID: "r", Name: "R", Members: []string{"oa/gpt-6.3-astra", "mm/minimax-m3"}, Levels: c.levels}); err != nil {
			t.Fatal(err)
		}
		if got := listed(magpieModels("codex")); !slices.Equal(got, c.codex) {
			t.Errorf("%v: Codex CLI's list %v, want %v", c.levels, got, c.codex)
		}
		if got := listed(provider.CodexListed()); !slices.Equal(got, c.codex) {
			t.Errorf("%v: the gateway's Codex list %v, want %v", c.levels, got, c.codex)
		}
		var mcode []string
		for _, m := range magpieModels("minimax-code") {
			if m.ID == "group/r" {
				mcode = m.Efforts
			}
		}
		if !slices.Equal(mcode, c.mcode) {
			t.Errorf("%v: MiniMax Code's list %v, want %v", c.levels, mcode, c.mcode)
		}
	}
}
