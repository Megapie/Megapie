package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormerPresetsStayOutOfCatalog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "partners.json")
	const old = `{
		"partners":[{"id":"listed","name":"Listed","chat":"https://listed.example"}],
		"seen":{
			"saved-relay":{"id":"saved-relay","name":"Saved","kind":"partner","anthropic":"https://relay.example","searches":true},
			"promo":{"id":"promo","name":"Promo","plugin":"some-plugin"},
			"openrouter":{"id":"openrouter","name":"Conflict","chat":"https://other.example"},
			"bad":{"id":"bad","name":"Bad","chat":"http://insecure.example"},
			"different":{"id":"alias","name":"Alias","chat":"https://other.example"}
		}
	}`
	if err := os.WriteFile(path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	seen := readLegacyPresets(path)
	pr, ok := seen["saved-relay"]
	if !ok || len(seen) != 1 || pr.Kind != KindRelay {
		t.Fatalf("saved presets = %+v", seen)
	}
	t.Cleanup(LegacyPresetsForTest(pr))
	p := Provider{Preset: "saved-relay", Anthropic: "https://relay.example"}
	if !PresetSearches(p) {
		t.Error("saved relay lost its own search")
	}
	for _, item := range Presets() {
		if item.ID == p.Preset || item.ID == "listed" || item.Kind == "partner" {
			t.Errorf("old entry in add list: %s", item.ID)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != old {
		t.Fatalf("old cache changed: %v", err)
	}
}

func TestRemovedRelaysStayRemoved(t *testing.T) {
	probeSandbox(t)
	ids := removedRelayPresets
	if len(ids) != 7 {
		t.Fatalf("expected seven discontinued relays, got %d", len(ids))
	}
	seen := map[string]PresetDef{}
	var old []Provider
	for _, id := range ids {
		if _, err := FromPreset(id); err == nil {
			t.Errorf("%s still available to add", id)
		}
		seen[id] = PresetDef{ID: id, Name: "Old", Chat: "https://relay.example/v1"}
		old = append(old, Provider{ID: "old-" + id, Preset: id, Chat: "https://relay.example/v1", Key: "test"})
	}
	write := func(path string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cache := filepath.Join(t.TempDir(), "partners.json")
	write(cache, map[string]any{"seen": seen})
	if got := readLegacyPresets(cache); len(got) != 0 {
		t.Errorf("old cache brought back %d relays", len(got))
	}
	custom := Provider{ID: ids[0], Name: "Custom", Chat: "https://custom.example/v1", Key: "custom-key"}
	write(Path(), file{Providers: append(old, custom)})
	check := func() {
		t.Helper()
		ps, err := Stored()
		if err != nil || len(ps) != 1 || ps[0].ID != custom.ID || ps[0].Key != custom.Key {
			t.Errorf("expected only the custom provider, got %d, %v", len(ps), err)
		}
	}
	check()
	if got := storedProviders(); len(got) != 1 || got[0].ID != custom.ID {
		t.Errorf("gateway still sees %d providers", len(got))
	}
	if err := Save(old[0]); err == nil {
		t.Error("stale preset accepted")
	}
	if added, replaced, err := Restore(old); err != nil || added+replaced != 0 {
		t.Errorf("restore added %d, replaced %d: %v", added, replaced, err)
	}
	if err := Save(custom); err != nil {
		t.Fatal(err)
	}
	check()
	if b, err := os.ReadFile(Path()); err != nil || strings.Contains(string(b), "old-") {
		t.Errorf("old preset still on disk after save: %v", err)
	}
	if err := Mirror(append(old, custom), nil); err != nil {
		t.Fatal(err)
	}
	check()
	for _, id := range []string{"siliconflow", "modelscope", "openrouter"} {
		if _, err := FromPreset(id); err != nil {
			t.Errorf("kept preset %s: %v", id, err)
		}
	}
}
