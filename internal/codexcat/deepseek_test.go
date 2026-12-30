package codexcat

import (
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
)

func TestGeneratedModelsDoNotSelectClientBehaviorByVendor(t *testing.T) {
	cacheHome(t, `{"models":[]}`)
	ms := []catalog.Model{
		{ID: "deepseek/deepseek-v4-pro", Name: "DeepSeek"},
		{ID: "deepseek/deepseek-flash", Name: "Flash", Images: true},
		{ID: "opencode-go/deepseek-v4.1-flash", Name: "Relay", Images: true},
		{ID: "group/deepseek", Name: "Group"},
	}
	byID := entryBySlug(t, ms)
	for _, m := range ms {
		id, e := m.ID, byID[m.ID]
		if e["shell_type"] != "unified_exec" || e["support_verbosity"] != false || e["default_verbosity"] != nil || e["default_reasoning_summary"] != nil || e["supports_image_detail_original"] != nil {
			t.Errorf("%s: unexpected Codex preferences: %v", id, e)
		}
		want := []any{"text"}
		if m.Images {
			want = append(want, "image")
		}
		if kinds, ok := e["input_modalities"].([]any); !ok || !slices.Equal(kinds, want) {
			t.Errorf("%s: modalities %v, want %v", id, kinds, want)
		}
	}
}
