package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/settings"
)

// Codex sends Persistent to the ChatGPT backend as reasoning.effort
// "disabled"; another agent that read "persistent" in the account's list
// sends it as listed, which the backend doesn't take.
func TestCodexBodyPersistentIsDisabled(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(`{"models":[{"slug":"gpt-6.3-astra","model_messages":{"instructions_template":"You are Codex."}}]}`), 0o644)

	for in, want := range map[string]string{"persistent": "disabled", "disabled": "disabled", "max": "max", "ultra": "max", "high": "high"} {
		out := codexBody([]byte(`{"model":"gpt-6.3-astra","reasoning":{"effort":"` + in + `"},"input":"hi"}`))
		var m struct {
			Reasoning map[string]any `json:"reasoning"`
		}
		if err := json.Unmarshal(out, &m); err != nil {
			t.Fatal(err)
		}
		if m.Reasoning["effort"] != want {
			t.Errorf("%s: sent %v, want %s (%s)", in, m.Reasoning["effort"], want, out)
		}
	}
}

// MiPoNianYou on X: a custom provider's Astra had no Persistent though the
// provider serves it, and magpie lowered it to max. The cases that leave it
// out: a relay's own name for it, a list with no levels or "none" alone,
// an API set to Chat, a list saying Chat alone, a provider typed with a
// Chat address alone. The user gives it by hand where the model is asked
// on Responses, whatever it is called; elsewhere it is refused, saying
// why, and one given before the API was changed is dropped by every reader.
func TestPersistentGivenByHand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))

	levels := []string{"low", "medium", "high", "xhigh", "max"}
	given := append(slices.Clone(levels), "persistent")
	for _, c := range []struct {
		p  Provider
		ms []catalog.Model
	}{
		{Provider{ID: "relay", Name: "Relay", Key: "k", Responses: "https://relay.invalid/v1", Chat: "https://relay.invalid/v1"}, []catalog.Model{
			{ID: "house-day", Efforts: levels}, {ID: "gpt-6.3-astra"}, {ID: "[A] gpt-6.3-astra", Efforts: []string{"none"}},
			{ID: "chat-listed", Efforts: levels, APIs: []string{"chat"}}, {ID: "house-other", Efforts: levels},
		}},
		{Provider{ID: "chatonly", Name: "Chat only", Key: "k", Chat: "https://chat.invalid/v1"}, []catalog.Model{{ID: "gpt-6.3-astra", Efforts: levels}}},
	} {
		for _, m := range c.ms {
			c.p.Models = append(c.p.Models, m.ID)
		}
		if err := Save(c.p); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive(c.p.ID, c.p.Base(c.p.Speaks()[0]), c.ms); err != nil {
			t.Fatal(err)
		}
	}
	at := func(ref string) (Provider, string) {
		t.Helper()
		id, model, _ := strings.Cut(ref, "/")
		p, err := Find(id)
		if err != nil {
			t.Fatal(err)
		}
		return *p, model
	}
	has := func(ref string) bool { p, model := at(ref); return p.HasPersistent(model) }

	// nobody ticked it: not one of them has it
	for _, ref := range []string{"relay/house-day", "relay/chat-listed", "relay/house-other", "chatonly/gpt-6.3-astra"} {
		if has(ref) {
			t.Errorf("%s has Persistent with nobody's word", ref)
		}
	}
	// the CLI's words: in place of the list's levels, and to a model whose
	// levels aren't known
	word := "low-persistent"
	for _, ref := range []string{"relay/house-day", "relay/[A] gpt-6.3-astra", "relay/gpt-6.3-astra"} {
		if _, err := ChangeModelSpec(ref, SpecChange{ReasoningOverride: &word}); err != nil {
			t.Fatalf("%s: %v", ref, err)
		}
		p, model := at(ref)
		if got := p.Efforts(model); !slices.Equal(got, given) || !has(ref) {
			t.Errorf("%s given by hand: %v", ref, got)
		}
		if got := p.Known(model); !slices.Equal(got, given) {
			t.Errorf("%s: Known %v", ref, got)
		}
		if e := entryFor(p, catalog.Model{ID: model, Efforts: levels}, settings.Ref()); !slices.Equal(e.Efforts, given) {
			t.Errorf("%s in the agents' lists: %v", ref, e.Efforts)
		}
	}
	if has("relay/house-other") {
		t.Error("another model of the provider has it too")
	}
	// where the model isn't asked on Responses: refused, in words
	for _, ref := range []string{"relay/chat-listed", "chatonly/gpt-6.3-astra"} {
		_, err := ChangeModelSpec(ref, SpecChange{ReasoningOverride: &word})
		if err == nil || !strings.Contains(err.Error(), "Responses API only") {
			t.Errorf("%s: %v", ref, err)
		}
		if has(ref) {
			t.Errorf("%s has it after the refusal", ref)
		}
	}
	// set to Chat after: gone from every reader, back with Responses
	for api, want := range map[string]bool{"chat": false, "responses": true} {
		if err := SetModelAPI("relay/house-day", api); err != nil {
			t.Fatal(err)
		}
		if p, model := at("relay/house-day"); has("relay/house-day") != want || slices.Contains(p.Known(model), "persistent") != want {
			t.Errorf("asked on %s: %v", api, p.Efforts(model))
		}
	}
	// the provider editor's Save: the tick with the API that can say it,
	// and with one that can't, which drops the tick and keeps the rest
	for _, c := range []struct {
		api  string
		want []string
	}{{"responses", given}, {"chat", levels}} {
		if err := SetModelPrefs("relay", map[string]ModelPref{"chat-listed": {API: new(c.api), Override: new(slices.Clone(given))}}); err != nil {
			t.Fatalf("saved with %s: %v", c.api, err)
		}
		if p, model := at("relay/chat-listed"); !slices.Equal(p.Efforts(model), c.want) {
			t.Errorf("saved with %s: %v, want %v", c.api, p.Efforts(model), c.want)
		}
	}
	// an account's list is its vendor's: not given by hand, and kept where
	// the list says it
	codex := Provider{ID: "codex", Account: &Account{Agent: "codex"}}
	if slices.Contains(codex.HandLevels("gpt-6.3-sol"), "persistent") {
		t.Error("an account's model can be given it by hand")
	}
	s := settings.Load()
	s.ModelEfforts = map[string][]string{"codex/gpt-6.3-astra": {"high", "persistent"}}
	if e := entryFor(codex, catalog.Model{ID: "gpt-6.3-astra", Efforts: given}, &s); !slices.Equal(e.Efforts, []string{"high", "persistent"}) {
		t.Errorf("a ChatGPT account's Astra kept at high and Persistent: %v", e.Efforts)
	}
}
