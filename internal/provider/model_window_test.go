package provider

import (
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/settings"
)

func TestCatalogKeepsModelAndProviderWindows(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	catalog.Changed = nil
	long := catalog.Model{ID: "long", Context: 1_000_000}
	short := catalog.Model{ID: "short", Context: 128_000}
	none := catalog.Model{ID: "no-window-anywhere-xyz"}
	plain := Provider{ID: "a"}

	win := func(p Provider, m catalog.Model) int { return p.WindowOf(m) }
	for _, tc := range []struct {
		name string
		p    Provider
		m    catalog.Model
		want int
	}{
		{"listed window", plain, long, 1_000_000},
		{"shorter stays", plain, short, 128_000},
		{"unknown stays unknown", plain, none, 0},
		{"the model's own wins", Provider{ID: "a", Contexts: map[string]int{"long": 500_000}}, long, 500_000},
		{"its provider's own wins", Provider{ID: "a", Contexts: map[string]int{"*": 400_000}}, long, 400_000},
		{"unrelated override", Provider{ID: "a", Contexts: map[string]int{"other": 500_000}}, long, 1_000_000},
		{"provider cannot inflate a listed window", Provider{ID: "a", Contexts: map[string]int{"*": 400_000}}, short, 128_000},
		{"model overrides provider", Provider{ID: "a", Contexts: map[string]int{"*": 100_000, "long": 850_000}}, long, 850_000},
	} {
		if got := win(tc.p, tc.m); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
		// the catalog's entry says what the page does
		if got := entryFor(tc.p, tc.m, settings.Ref()).Context; got != tc.want {
			t.Errorf("%s: entry %d, want %d", tc.name, got, tc.want)
		}
	}
	if ListedWindow(long) != 1_000_000 {
		t.Errorf("the vendor's own window changed: %d", ListedWindow(long))
	}
}
