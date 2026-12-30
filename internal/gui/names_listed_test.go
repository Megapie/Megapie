package gui

import (
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestNamesListedReachTheEditors(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for _, id := range []string{"a", "b"} {
		if err := provider.Save(provider.Provider{ID: id, Name: strings.ToUpper(id) + " Cloud", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"x"}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.Save(provider.Provider{ID: "c", Name: "C Cloud", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"y"}}); err != nil {
		t.Fatal(err)
	}
	twin := map[string]bool{}
	for _, p := range providersState().Providers {
		for _, m := range p.Models {
			if m.On {
				twin[p.ID+"/"+m.ID] = m.Twin
			}
		}
	}
	if want := map[string]bool{"a/x": true, "b/x": true, "c/y": false}; !maps.Equal(twin, want) {
		t.Fatalf("twins: %v, want %v", twin, want)
	}
}
