package gui

import (
	"os"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/provider/providertest"
)

func TestTokenPlanVideoTheUserMarksListed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	p, err := provider.FromPreset("qwen-token-plan")
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Key = "qwen", "sk-sp-key"
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("qwen", p.Chat, []catalog.Model{{ID: "decision-model"}, {ID: "happywan"}}); err != nil {
		t.Fatal(err)
	}
	if err := providertest.SetModelKind("qwen/happywan", provider.KindVideo); err != nil {
		t.Fatal(err)
	}
	q, err := provider.Find("qwen")
	if err != nil {
		t.Fatal(err)
	}
	got := providerInfo(*q, nil)
	if !slices.Contains(got.FilmIDs, "happywan") || !slices.Contains(got.FilmIDs, "wan3.0-video") || got.MediaKinds["happywan"] != provider.KindVideo {
		t.Fatalf("editor: videos %v kinds %v", got.FilmIDs, got.MediaKinds)
	}
}
