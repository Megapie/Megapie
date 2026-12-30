package codexcat

import (
	"encoding/json"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
)

// realLemonawa on X, #3843: a Codex app restarted while magpie had it
// taken over holds magpie's list, and when the account's allowance came
// back magpie set the model back to gpt-6.2-astra, which that list
// lacked, so the composer read "Custom". magpie's list has each of the
// account's own models under its bare slug too, hidden.
func TestWithBareSlugs(t *testing.T) {
	list := Reader{}.List([]catalog.Model{
		{ID: "codex/gpt-6.2-astra", Name: "GPT-6.2 Astra"},
		{ID: "relay/claude-opus-5.5", Name: "Claude Opus 5.5"},
	}, nil).WithBareSlugs()
	out := listJSON(t, list)
	var l struct {
		Models []map[string]any `json:"models"`
	}
	if err := json.Unmarshal(out, &l); err != nil {
		t.Fatal(err)
	}
	slugs := map[string]map[string]any{}
	count := map[string]int{}
	for _, e := range l.Models {
		s, _ := e["slug"].(string)
		slugs[s] = e
		count[s]++
	}
	own, bare := slugs["codex/gpt-6.2-astra"], slugs["gpt-6.2-astra"]
	if own == nil || own["visibility"] != "list" {
		t.Fatalf("the account's model: %v\n%s", own, out)
	}
	if bare == nil {
		t.Fatalf("gpt-6.2-astra, the model the reset sets, is not in MegaPie's list:\n%s", out)
	}
	if bare["visibility"] != "hide" || bare["display_name"] != own["display_name"] {
		t.Errorf("not the account's entry, hidden: %v", bare)
	}
	if len(l.Models) != 3 || count["gpt-6.2-astra"] != 1 || slugs["claude-opus-5.5"] != nil {
		t.Errorf("want one twin, for the ChatGPT account's model alone: %v", count)
	}
	// written again, nothing more is added
	if again := listJSON(t, list.WithBareSlugs()); string(again) != string(out) {
		t.Errorf("a second pass changed the list:\n%s", again)
	}
	// a list with no ChatGPT model is handed back as it was
	plain := Reader{}.List([]catalog.Model{{ID: "relay/claude-opus-5.5", Name: "Claude Opus 5.5"}}, nil)
	if got := listJSON(t, plain.WithBareSlugs()); string(got) != string(listJSON(t, plain)) {
		t.Errorf("a list with no ChatGPT model changed:\n%s", got)
	}
}

func TestBareSlugsPreserveProviderFieldsAndDoNotShadow(t *testing.T) {
	entry := map[string]any{"slug": "codex/a", "visibility": "list", "priority": 1, "vendor": json.Number("9007199254740993")}
	list := List{Models: []any{
		entry,
		&model{Slug: "codex/b", Visibility: "hide", Priority: 2},
		&model{Slug: "codex/c", Visibility: "list", Priority: 3},
		&model{Slug: "c", Visibility: "list", Priority: 4},
	}}
	got := list.WithBareSlugs()
	if len(got.Models) != 5 || entry["slug"] != "codex/a" || entry["visibility"] != "list" || entry["priority"] != 1 {
		t.Fatalf("changed original or created an unwanted alias: %s", listJSON(t, got))
	}
	twin := got.Models[4].(map[string]any)
	if twin["slug"] != "a" || twin["visibility"] != "hide" || twin["priority"] != 5 || twin["vendor"] != entry["vendor"] {
		t.Errorf("alias = %+v", twin)
	}
}
