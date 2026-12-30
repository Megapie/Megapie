package agent

import (
	"encoding/json"
	"testing"

	"github.com/yetone/magpie/internal/codexcat"
	"github.com/yetone/magpie/internal/provider"
)

func TestCodexGroupsDoNotInheritMemberInstructions(t *testing.T) {
	syncHome(t)
	for _, p := range []provider.Provider{
		{ID: "prova", Name: "Prov A", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"gpt-6.3-astra", "glm-4.6"}},
		{ID: "provb", Name: "Prov B", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"gpt-6.3-astra", "glm-4.6"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.SaveGroup(provider.Group{ID: "astra", Name: "Astra", Members: []string{"prova/gpt-6.3-astra", "provb/gpt-6.3-astra"}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{ID: "mixed", Name: "Mixed", Members: []string{"prova/gpt-6.3-astra", "provb/glm-4.6"}}); err != nil {
		t.Fatal(err)
	}
	ms := magpieModels("codex")
	var cat struct {
		Models []struct {
			Slug         string `json:"slug"`
			Instructions string `json:"base_instructions"`
		} `json:"models"`
	}
	if err := json.Unmarshal(codexcat.Catalog(ms), &cat); err != nil {
		t.Fatal(err)
	}
	text := map[string]string{}
	for _, e := range cat.Models {
		text[e.Slug] = e.Instructions
	}
	for _, id := range []string{"prova/gpt-6.3-astra", "group/astra", "group/mixed"} {
		if prompt, ok := text[id]; !ok || prompt != codexcat.Prompt {
			t.Errorf("%s: listed %v, instructions %q", id, ok, prompt)
		}
	}
}

func TestLocalCodexCatalogKeepsProviderInstructionsAndModelNote(t *testing.T) {
	syncHome(t)
	p := &provider.Provider{ID: "relay", Name: "Relay", Chat: "http://127.0.0.1:1/v1"}
	shown := []provider.Entry{{
		ID: "relay/sample", Provider: p, Model: "sample", Note: "My note", Images: true,
		Codex: json.RawMessage(`{"slug":"sample","base_instructions":"Vendor prompt","description":"Original description","vendor_field":"retain"}`),
	}}
	type entry struct {
		Slug        string `json:"slug"`
		Prompt      string `json:"base_instructions"`
		Description string `json:"description"`
		Vendor      string `json:"vendor_field"`
	}
	check := func(name string, b []byte) {
		t.Helper()
		var got struct {
			Models []entry `json:"models"`
		}
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		want := entry{"relay/sample", "Vendor prompt", "My note via MegaPie", "retain"}
		if len(got.Models) != 1 || got.Models[0] != want {
			t.Errorf("%s: got %.112v, want %+v", name, got.Models, want)
		}
	}
	check("gateway", codexcat.Catalog(provider.CodexCatalog(shown)))
	for _, agent := range []string{"codex", "t3code"} {
		check(agent, codexcat.Catalog(modelsOfEntries(agent, shown)))
	}
}
