package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// keyWith saves an API key provider whose one enabled model is model, at
// price a million tokens in and out, seeing or not.
func keyWith(t *testing.T, p provider.Provider, model string, price float64, sees bool) {
	t.Helper()
	p.Name, p.Key, p.Models = p.ID, p.ID+"-key", []string{model}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	m := catalog.Model{ID: model, Price: &catalog.Price{Input: price / 2, Output: price / 2}}
	if sees {
		m.Images, m.ImageInput = true, imageInputBool(true)
	}
	if err := catalog.SaveLive(p.ID, p.Responses+p.Anthropic+p.Chat, []catalog.Model{m}); err != nil {
		t.Fatal(err)
	}
}

// Image recognition left to magpie doesn't describe on a subscription's
// flagship while a key has a model that sees: a Codex account with only
// GPT-6.1 Sol enabled ranked before every key, and held the pick once it
// had it, so every image (and, through the same pick, memory's distill
// and dream, translation and group drafts) went to Sol while a key's
// Flash sat below it (#8989). Sol is still asked when the Flash can't
// describe, and a small model on the plan goes first as before.
func TestGroupDraftModelNotOnAPlansFlagship(t *testing.T) {
	codexSignedIn(t)
	if err := catalog.SaveLive("codex", provider.CodexBase, []catalog.Model{
		{ID: "gpt-6.1-sol", Images: true, ImageInput: imageInputBool(true), Price: &catalog.Price{Input: 1.25, Output: 10}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := GroupDraftModel(); got != "codex/gpt-6.1-sol" {
		t.Fatalf("GroupDraftModel = %q with Sol the only model that sees", got)
	}

	keyWith(t, provider.Provider{ID: "keyed", Chat: "http://keyed.invalid/v1"}, "gemini-3-flash", 2.8, true)
	if got := GroupDraftModel(); got != "keyed/gemini-3-flash" {
		t.Fatalf("GroupDraftModel = %q, want the key's Flash before the Codex plan's flagship it was held to", got)
	}
	if r := draftModels(); len(r) != 2 || r[1].model != "codex/gpt-6.1-sol" {
		t.Fatalf("draftModels = %+v, want Sol kept after the Flash", r)
	}

	// Luna enabled on the plan: the plan's small model, held, as before
	if err := catalog.SaveLive("codex", provider.CodexBase, []catalog.Model{
		{ID: "gpt-6.1-sol", Images: true, ImageInput: imageInputBool(true), Price: &catalog.Price{Input: 1.25, Output: 10}},
		{ID: "gpt-6-luna", Images: true, ImageInput: imageInputBool(true), Price: &catalog.Price{Input: 0.25, Output: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := GroupDraftModel(); got != "codex/gpt-6-luna" {
		t.Fatalf("GroupDraftModel = %q, want the Codex plan's Luna", got)
	}
}
