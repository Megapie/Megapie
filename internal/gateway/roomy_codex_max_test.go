package gateway

import (
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// A ChatGPT account is weighed by the most its Codex list says the model
// takes, max_context_window, not by the window Codex holds a conversation
// to (kdajenks on X: a Pro and a Plus account's gpt-6.2-sol, context_window
// 500000 and max_context_window 872000, were passed over as "request
// longer than its 500K window" for a request either would take). Past
// that most it is still left out, with that most as its window; a window
// the user set on the model is still the one weighed; and another
// vendor's model whose list gives a most above its window (Copilot's long
// tier) is left out at its window as before.
func TestCodexAccountWeighedByItsListsMost(t *testing.T) {
	fresh(t)
	codexChatGPTAuth(t, "pro@example.com")
	const model = "gpt-6.2-sol"
	// Codex's own list, as the reporter's accounts have it
	if err := catalog.SaveLive("codex", provider.CodexBase, []catalog.Model{{ID: model, Context: 500000, MaxContext: 872000}}); err != nil {
		t.Fatal(err)
	}
	// another vendor serving the same id, its list saying the same
	const otherURL = "http://127.0.0.1:1/v1"
	if err := provider.Save(provider.Provider{ID: "other", Name: "Other", Key: "k", Chat: otherURL, Models: []string{model}}); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive("other", otherURL, []catalog.Model{{ID: model, Context: 500000, MaxContext: 872000}}); err != nil {
		t.Fatal(err)
	}
	codex := candidate{p: codexAccount(), model: model, rest: "codex"}
	other, err := provider.Find("other")
	if err != nil {
		t.Fatal(err)
	}
	oth := candidate{p: *other, model: model, rest: "other"}
	big := candidate{p: provider.Provider{ID: "big", Contexts: map[string]int{model: 2000000}}, model: model, rest: "big"}
	served := provider.ServedModels
	if w := windowIn(served, codex.p, model); w != 500000 {
		t.Fatalf("the Codex account's window is %d, want its list's 500000", w)
	}
	if w := windowIn(served, oth.p, model); w != 500000 {
		t.Fatalf("the other vendor's window is %d, want its list's 500000", w)
	}

	ids := func(cs []candidate) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.rest)
		}
		return out
	}
	skipped := func(rows []Weighed) []string {
		var ids []string
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		return ids
	}
	ask := func(words int, cs ...candidate) ([]candidate, planned, []Weighed) {
		t.Helper()
		var pl planned
		for _, c := range cs {
			pl.order = append(pl.order, Weighed{ID: c.rest, Provider: c.p.ID})
		}
		body := `{"model":"g","messages":[{"role":"user","content":"` + strings.Repeat("word ", words) + `"}]}`
		return roomy(cs, pl, provider.Chat, []byte(body))
	}

	// about 600K tokens (five bytes a word, four a token): past both
	// windows, within both mosts
	got, pl, smallW := ask(480000, codex, oth, big)
	if !slices.Equal(ids(got), []string{"codex", "big"}) || !slices.Equal(skipped(smallW), []string{"other"}) {
		t.Fatalf("about 600K tokens: asked %v, left out %v; want the Codex account asked and the other vendor left out", ids(got), skipped(smallW))
	}
	if len(pl.order) != 2 || len(smallW) != 1 || smallW[0].Window != 500000 {
		t.Fatalf("about 600K tokens: order %+v, left %+v", pl.order, smallW)
	}

	// about 900K tokens: past the Codex account's most too, which the
	// trace tells as its window
	got, _, smallW = ask(720000, codex, oth, big)
	if !slices.Equal(ids(got), []string{"big"}) || !slices.Equal(skipped(smallW), []string{"codex", "other"}) {
		t.Fatalf("about 900K tokens: asked %v, left out %v", ids(got), skipped(smallW))
	}
	if len(smallW) != 2 || smallW[0].Window != 872000 || smallW[1].Window != 500000 {
		t.Fatalf("about 900K tokens: left %+v, want the Codex account's 872000 and the other's 500000", smallW)
	}

	// a window the user set on the model is the one weighed
	own := codex
	own.p.Contexts = map[string]int{model: 500000}
	got, _, smallW = ask(480000, own, big)
	if !slices.Equal(ids(got), []string{"big"}) || !slices.Equal(skipped(smallW), []string{"codex"}) {
		t.Fatalf("the user's own 500K: asked %v, left out %v", ids(got), skipped(smallW))
	}
}
