package codexcat

import (
	"encoding/json"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
)

func TestUltraDoesNotSelectMultiAgentVersion(t *testing.T) {
	cacheHome(t, `{"etag":"W/\"a\"","models":[]}`)
	ms := []catalog.Model{
		{ID: "copilot/gpt-6.1-sol", Name: "GPT-6.1 Sol", Efforts: []string{"low", "high", "max", "ultra"}},
		{ID: "copilot/gpt-6-luna", Name: "GPT-6 Luna", Efforts: []string{"low", "high", "max"}},
		{ID: "group/sol", Name: "sol", Efforts: []string{"low", "high", "max", "ultra"}, Fast: true},
	}
	got := entryBySlug(t, ms)
	for _, m := range ms {
		if _, ok := got[m.ID]["multi_agent_version"]; ok || got[m.ID] == nil {
			t.Errorf("%s: missing model or unexpected multi-agent version", m.ID)
		}
	}
}

func TestUltraDoesNotCopySubagentEffortAcrossProviders(t *testing.T) {
	levels := `[{"effort":"low"},{"effort":"medium"},{"effort":"high"},{"effort":"xhigh"},{"effort":"max"},{"effort":"ultra"}]`
	cacheHome(t, `{"etag":"W/\"a\"","models":[`+
		`{"slug":"gpt-6-astra","multi_agent_version":"v2","multi_agent_reasoning_effort":"xhigh","supported_reasoning_levels":`+levels+`},`+
		`{"slug":"gpt-6-sol","multi_agent_version":"v2","supported_reasoning_levels":`+levels+`}]}`)
	all := []string{"low", "medium", "high", "xhigh", "max", "ultra"}
	ms := []catalog.Model{
		{ID: "s2a/gpt-6-astra", Name: "gpt-6-astra", Efforts: all},
		{ID: "relay/openai/gpt-6-astra-2026-09-14", Name: "astra snapshot", Efforts: all},
		{ID: "s2a/gpt-6-sol", Name: "gpt-6-sol", Efforts: all},
		{ID: "cheap/gpt-6-astra", Name: "no ultra", Efforts: []string{"low", "high", "xhigh"}},
		{ID: "short/gpt-6-astra", Name: "no xhigh", Efforts: []string{"low", "high", "max", "ultra"}},
	}
	got := entryBySlug(t, ms)
	if len(got) != len(ms) {
		t.Fatalf("got %d models, want %d", len(got), len(ms))
	}
	for _, m := range got {
		if effort, ok := m["multi_agent_reasoning_effort"]; ok {
			t.Errorf("%s: unexpected multi_agent_reasoning_effort %v", m["slug"], effort)
		}
	}
}

func TestRelayKeepsMultiAgentVersion(t *testing.T) {
	cacheHome(t, `{"etag":"W/\"a\"","models":[]}`)
	listed := json.RawMessage(`{"slug":"gpt-6-astra","display_name":"GPT-6 Astra","description":"x","base_instructions":"y",` +
		`"multi_agent_version":"v2","multi_agent_reasoning_effort":"high","supported_reasoning_levels":[{"effort":"low","description":"l"},{"effort":"ultra","description":"u"}],` +
		`"shell_type":"shell_command","visibility":"list"}`)
	ultra := []string{"low", "ultra"}
	ms := []catalog.Model{
		{ID: "relay/gpt-6-astra", Name: "gpt-6-astra", Efforts: ultra, Codex: listed},
		{ID: "cpa/gpt-6.1-terra", Name: "gpt-6.1-terra", Efforts: ultra},
		{ID: "copilot/gpt-6.1-sol", Name: "GPT-6.1 Sol", Efforts: ultra},
	}
	got := entryBySlug(t, ms)
	entry := got["relay/gpt-6-astra"]
	if entry["multi_agent_version"] != "v2" || entry["multi_agent_reasoning_effort"] != "high" {
		t.Fatalf("upstream version or effort changed: %v, %v", entry["multi_agent_version"], entry["multi_agent_reasoning_effort"])
	}
	for _, m := range ms[1:] {
		if _, ok := got[m.ID]["multi_agent_version"]; ok || got[m.ID] == nil {
			t.Errorf("%s: missing model or unexpected multi-agent version", m.ID)
		}
	}
}
