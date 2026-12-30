package provider

import (
	"reflect"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

func TestModelIDMovesJobReferences(t *testing.T) {
	localIDHome(t)
	s := settings.Load()
	s.AgySubagentModel = "relay-a/grok-4.6"
	s.DesktopSubagentModel = "relay-a/grok-4.6"
	s.DshCompactModel = "relay-b/grok-4.6"
	s.AgentContexts = map[string]map[string]int{
		"codex":  {"relay-a/grok-4.6": 64000, "relay-a/renamed": 128000, "relay-a/*": 32000},
		"claude": {"magpie/relay-a/grok-4.6": 96000, "relay-b/grok-4.6": 16000},
	}
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	setID(t, "relay-a/grok-4.6", "renamed")
	s = settings.Load()
	if s.AgySubagentModel != "relay-a/renamed" || s.DesktopSubagentModel != "relay-a/renamed" ||
		s.DshCompactModel != "relay-b/grok-4.6" {
		t.Errorf("model picks after rename: agy=%q desktop=%q dsh=%q", s.AgySubagentModel, s.DesktopSubagentModel, s.DshCompactModel)
	}
	if want := map[string]map[string]int{
		"codex":  {"relay-a/renamed": 128000, "relay-a/*": 32000},
		"claude": {"magpie/relay-a/renamed": 96000, "relay-b/grok-4.6": 16000},
	}; !reflect.DeepEqual(s.AgentContexts, want) {
		t.Errorf("AgentContexts = %v, want %v", s.AgentContexts, want)
	}
	setID(t, "relay-a/renamed", "second")
	setID(t, "relay-a/second", "")
	s = settings.Load()
	if s.AgySubagentModel != "relay-a/grok-4.6" || s.DesktopSubagentModel != "relay-a/grok-4.6" || s.DshCompactModel != "relay-b/grok-4.6" || s.AgentContexts["codex"]["relay-a/grok-4.6"] != 128000 {
		t.Errorf("reset lost the job references: agy=%q desktop=%q dsh=%q contexts=%v", s.AgySubagentModel, s.DesktopSubagentModel, s.DshCompactModel, s.AgentContexts)
	}
}
