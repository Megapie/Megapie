package gateway

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/codexcat"
	"github.com/yetone/magpie/internal/provider"
)

func TestCodexListsNativeImageSupport(t *testing.T) {
	eyed(t)
	images := func() map[string]bool {
		out := map[string]bool{}
		for _, m := range provider.CodexListed() {
			out[m.ID] = m.Images
		}
		return out
	}
	modalities := func(id string) []string {
		b, _ := json.Marshal(codexcat.Local().Entries(provider.CodexListed(), 0))
		var es []struct {
			Slug string   `json:"slug"`
			In   []string `json:"input_modalities"`
		}
		_ = json.Unmarshal(b, &es)
		for _, e := range es {
			if e.Slug == id {
				return e.In
			}
		}
		return nil
	}
	if got := images(); got["probe/text"] || !got["probe/eye"] {
		t.Fatalf("Codex image support: %v", got)
	}
	for id, want := range map[string]bool{"probe/text": false, "probe/eye": true} {
		if in := modalities(id); !slices.Contains(in, "text") || slices.Contains(in, "image") != want {
			t.Errorf("%s input_modalities = %v", id, in)
		}
	}
}
