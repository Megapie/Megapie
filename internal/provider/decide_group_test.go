package provider

import (
	"strings"
	"testing"
)

// A group of decision models alone saves, answers System One and stays out
// of the agents' catalog; one beside chat models, or inside a chat group,
// or with what shapes a conversation, is refused (ARNO on Discord).
func TestDecisionGroup(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, p := range []Provider{
		{ID: "a", Name: "a", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m"}},
		{ID: "ja", Name: "JA", Key: "k1", Decide: "http://127.0.0.1:1/v1"},
		{ID: "jb", Name: "JB", Key: "k2", Decide: "http://127.0.0.1:1/v1"},
	} {
		if err := Save(p); err != nil {
			t.Fatal(err)
		}
	}
	id := AutoGroupID(JevLatest)
	ref := "auto/" + JevLatest
	if g, off := DisabledGroup(ref); !off || g.ID != id {
		t.Fatalf("new group %s must be discovered and off before selection: %+v", ref, g)
	}
	if err := ConfigureGroup(id, []string{"ja/jev-latest", "jb/jev-latest"}, new(Ordered), new(true)); err != nil {
		t.Fatal(err)
	}
	g, ms, ok := FindGroup(ref)
	if !ok || !g.Decides() || !DecisionGroup(ms) || len(ms) != 2 {
		t.Fatalf("decision group %+v %+v %v", g, ms, ok)
	}
	if got, ok := GroupFor(JevLatest); !ok || got != GroupPrefix+id {
		t.Fatalf("by name: %q %v", got, ok)
	}
	if served := ServedDecisionGroups(); len(served) != 1 || served[0].Group.ID != id {
		t.Fatalf("decision catalog: %+v", served)
	}
	for _, e := range Catalog() {
		if e.ID == ref || e.Group == id || strings.HasPrefix(e.ID, GroupPrefix+id) {
			t.Fatalf("a decision group in the agents' catalog: %+v", e)
		}
	}
	if _, _, ok := Resolve(ref); ok {
		t.Fatal("a decision group resolves as a chat model")
	}
	for _, member := range []string{"a/m", ref, "ja/jev*", "ja/jev-latest:high"} {
		if err := ConfigureGroup(id, []string{"jb/jev-latest", member}, nil, nil); err == nil || !strings.Contains(err.Error(), "invalid group member") {
			t.Errorf("unexpected member %q: %v", member, err)
		}
	}
}
