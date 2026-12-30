package codexcat

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
)

func TestCodexGeneratedModelsDeclareOnlySourceCapabilities(t *testing.T) {
	cacheHome(t, `{"models":[{"slug":"gpt-6.3-astra","base_instructions":"account only","tool_mode":"code_mode_only","model_messages":{"instructions_template":"account only","persistent_turn_budget":{"budget_seconds":1},"persistent_instructions":"from another account"}}]}`)
	ms := []catalog.Model{
		{ID: "vendor/reasoner", Name: "Reasoner", Efforts: []string{"low", "high", "max"}, Context: 256000},
		{ID: "relay/gpt-6.3-astra", Name: "Astra at a relay", Efforts: []string{"low", "max"}, Context: 500000},
		{ID: "group/mix", Name: "Group", Efforts: []string{"medium", "high"}, Context: 256000},
		{ID: "vendor/explicit", Name: "Declared", Efforts: []string{"high", "ultra", "persistent"}},
		{ID: "local/unknown", Name: "Unknown"},
	}
	got := entryBySlug(t, ms)
	for _, m := range ms {
		e := got[m.ID]
		msgs, _ := e["model_messages"].(map[string]any)
		if e["base_instructions"] != Prompt || e["tool_mode"] != nil || msgs["persistent_turn_budget"] != nil || msgs["persistent_instructions"] != nil {
			t.Errorf("%s: expected instructions without a tool or persistent mode", m.ID)
		}
		if tools, ok := e["experimental_supported_tools"].([]any); !ok || len(tools) != 0 {
			t.Errorf("%s: experimental tools: %v", m.ID, tools)
		}
		var levels []string
		for _, v := range e["supported_reasoning_levels"].([]any) {
			levels = append(levels, v.(map[string]any)["effort"].(string))
		}
		if !slices.Equal(levels, m.Efforts) {
			t.Errorf("%s: got %v, want %v", m.ID, levels, m.Efforts)
		}
	}
}

func TestCodexCatalogPreservesUpstreamInstructionsAndModes(t *testing.T) {
	const native = `{"slug":"origin","auto_review_model_override":"upstream-review","base_instructions":"from provider","tool_mode":"code_mode_only","model_messages":{"instructions_template":"from provider","persistent_turn_budget":{"budget_seconds":1234}},"experimental_supported_tools":["clock"],"supported_reasoning_levels":[{"effort":"persistent","description":"provider mode"}]}`
	cacheHome(t, `{"models":[`+native+`]}`)
	got := entryBySlug(t, []catalog.Model{
		{ID: "codex/origin", Name: "Own"},
		{ID: "relay/origin", Name: "Relay", Codex: json.RawMessage(native), Efforts: []string{"persistent"}},
	})
	for _, slug := range []string{"codex/origin", "relay/origin"} {
		e := got[slug]
		if e["auto_review_model_override"] != "upstream-review" || e["base_instructions"] != "from provider" || e["tool_mode"] != "code_mode_only" ||
			e["model_messages"].(map[string]any)["persistent_turn_budget"].(map[string]any)["budget_seconds"] != float64(1234) ||
			e["experimental_supported_tools"].([]any)[0] != "clock" ||
			e["supported_reasoning_levels"].([]any)[0].(map[string]any)["description"] != "provider mode" {
			t.Errorf("%s lost source capabilities", slug)
		}
	}
}

func entryBySlug(t *testing.T, ms []catalog.Model) map[string]map[string]any {
	t.Helper()
	var got struct {
		Models []map[string]any `json:"models"`
	}
	if err := json.Unmarshal(Catalog(ms), &got); err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, e := range got.Models {
		out[e["slug"].(string)] = e
	}
	return out
}

func TestCodexPromptSource(t *testing.T) {
	cacheHome(t, `{"models":[]}`)
	if !strings.Contains(Prompt, "# AGENTS.md spec") || !strings.Contains(Prompt, "## Validating your work") {
		t.Fatal("missing Codex generic working instructions")
	}
	got := entryBySlug(t, []catalog.Model{
		{ID: "relay/own", Name: "Own", Codex: json.RawMessage(`{"slug":"own","model_messages":{"instructions_template":"custom"}}`)},
		{ID: "relay/blank", Name: "Blank", Codex: json.RawMessage(`{"slug":"blank","base_instructions":""}`)},
	})
	if got["relay/own"]["model_messages"].(map[string]any)["instructions_template"] != "custom" || got["relay/own"]["base_instructions"] != "custom" || got["relay/blank"]["base_instructions"] != "" {
		t.Error("provider template or explicit blank replaced")
	}
}

func TestTextModelKeepsItsNoteInCodexPicker(t *testing.T) {
	cacheHome(t, `{"models":[]}`)
	got := entryBySlug(t, []catalog.Model{{ID: "relay/chat", Name: "Chat", Note: "Only for proposals"}})["relay/chat"]
	desc, _ := got["description"].(string)
	if !strings.HasPrefix(desc, "Only for proposals (text only:") || got["display_name"] != "Chat" {
		t.Errorf("picker shows %q and %q", got["display_name"], desc)
	}
}
