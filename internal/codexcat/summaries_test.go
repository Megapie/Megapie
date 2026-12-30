package codexcat

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
)

// Codex before 0.145 loads no catalog an entry of which lacks
// supports_reasoning_summaries, and sends the effort and asks for the
// thinking summary only for a model whose entry says true (#1450): every
// entry says it, true for a model with effort levels.
func TestCodexCatalogReasoningSummaries(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	var got struct {
		Models []map[string]any `json:"models"`
	}
	json.Unmarshal(Catalog([]catalog.Model{
		{ID: "deepseek/deepseek-v4", Name: "v4", Efforts: []string{"high", "max"}},
		{ID: "fake/m1", Name: "m1"},
	}), &got)
	if len(got.Models) != 2 {
		t.Fatalf("%v", got)
	}
	if got.Models[0]["supports_reasoning_summaries"] != true {
		t.Errorf("a model with efforts: %v", got.Models[0]["supports_reasoning_summaries"])
	}
	if v, ok := got.Models[1]["supports_reasoning_summaries"]; !ok || v != false {
		t.Errorf("a model without efforts: %v %v", v, ok)
	}
}
