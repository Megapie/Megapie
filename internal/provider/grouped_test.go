package provider

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// groupedHome is TomXPRIME's case (#2105): one serves A, B and C, two
// serves A and B, so magpie finds a group for A and one for B, and C has
// one source. Both hide the models in a group.
func groupedHome(t testing.TB) {
	t.Helper()
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("MAGPIE_NO_ACCOUNTS", "1")
	Changed()
	for _, p := range []Provider{
		{ID: "one", Name: "One", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"A", "B", "C"}, HideGrouped: true},
		{ID: "two", Name: "Two", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"A", "B"}, HideGrouped: true},
	} {
		if err := Save(p); err != nil {
			t.Fatal(err)
		}
	}
}

func listedIDs(es []Entry) string {
	var out []string
	for _, e := range es {
		out = append(out, e.ID)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// listsAre fails unless every reader of a list says want for agent.
func listsAre(t *testing.T, when, agent, want string) {
	t.Helper()
	shown, _ := CatalogFor(agent)
	if got := listedIDs(shown); got != want {
		t.Errorf("%s: %q is listed %q, want %q", when, agent, got, want)
	}
	// each entry one at a time says the same as the list
	for _, id := range []string{"one/A", "one/B", "one/C", "two/A", "two/B"} {
		if _, ok := catalogEntry(agent, id); ok != slices.Contains(strings.Fields(listedIDs(CatalogOf(agent))), id) {
			t.Errorf("%s: %q: catalogEntry(%s) is %v, unlike CatalogOf", when, agent, id, ok)
		}
	}
	cat := Catalog()
	groups, n := CatalogGroups()
	if want := slices.DeleteFunc(slices.Clone(cat), func(e Entry) bool { return e.Group == "" }); n != len(cat) || listedIDs(groups) != listedIDs(want) {
		t.Errorf("%s: CatalogGroups %d, %q; Catalog %d, %q", when, n, listedIDs(groups), len(cat), listedIDs(want))
	}
}

func setGroup(t *testing.T, g Group) {
	t.Helper()
	if err := SaveGroup(g); err != nil {
		t.Fatal(err)
	}
}

// A provider can keep out of agents' lists only its models in a routing
// group (#2105): the reporter's A and B, over two providers, are listed as
// their groups, and C, with one source, by itself, until it joins a group
// and again once it leaves.
func TestHideGroupedFollowsTheGroups(t *testing.T) {
	groupedHome(t)
	const start = "auto/A auto/B one/C"
	for _, agent := range []string{"", "opencode", "codex"} {
		listsAre(t, "A and B in found groups", agent, start)
	}
	if got := listedIDs(Unlisted()); got != "one/A one/B two/A two/B" {
		t.Errorf("Unlisted %q", got)
	}
	if got := LeftToGroups(""); len(got) != 4 || !slices.Equal(got["one/A"], []string{"A"}) {
		t.Errorf("LeftToGroups %v", got)
	}

	setGroup(t, Group{Name: "G", Members: []string{"one/C"}})
	listsAre(t, "C added to a group", "opencode", "auto/A auto/B group/g")
	setGroup(t, Group{ID: "g", Name: "G", Members: []string{"two/A"}})
	listsAre(t, "C taken out of it", "opencode", "auto/A auto/B group/g one/C")

	// calls and routing are as they were
	for _, id := range []string{"one/A", "two/B"} {
		if _, _, ok := Resolve(id); !ok {
			t.Errorf("a request for %s is not served", id)
		}
	}
	if _, ms, ok := FindGroup("auto/A"); !ok || len(ms) != 2 {
		t.Errorf("auto/A has %v, %v", ms, ok)
	}
}

// A provider kept to other agents has no group in this agent's list from it
// alone, so its models aren't taken for one.
func TestHideGroupedBarredGroup(t *testing.T) {
	groupedHome(t)
	p, _ := Find("two")
	p.OnlyAgents = []string{"pi"}
	if err := Save(*p); err != nil {
		t.Fatal(err)
	}
	setGroup(t, Group{Name: "G", Members: []string{"two/A", "one/C"}})
	for _, agent := range []string{"pi", "opencode"} {
		shown, _ := CatalogFor(agent)
		var ids []string
		for _, e := range shown {
			ids = append(ids, e.ID)
		}
		for _, id := range []string{"one/A", "one/B", "one/C"} {
			at := map[string]string{"one/A": "auto/A", "one/B": "auto/B", "one/C": "group/g"}[id]
			if slices.Contains(ids, id) == slices.Contains(ids, at) {
				t.Errorf("%s: %s and %s must be listed one or the other: %v", agent, id, at, ids)
			}
		}
	}
}

// A key given none of the groups a model is left to is listed the model
// itself, put back where the list had it.
func TestHideGroupedStandIns(t *testing.T) {
	groupedHome(t)
	in := map[string][]string{}
	for _, s := range GroupStandIns("opencode") {
		in[s.Entry.ID] = s.Groups
	}
	if len(in) != 4 || !slices.Equal(in["one/A"], in["two/A"]) || len(in["one/A"]) != 1 {
		t.Fatalf("stand-ins %v", in)
	}
	if err := SetHiddenModels("pi", []string{"auto/A"}); err != nil {
		t.Fatal(err)
	}
	for _, s := range GroupStandIns("pi") {
		if s.Entry.Model == "A" {
			t.Errorf("%s stands in for %v in pi's list, which has no such group", s.Entry.ID, s.Groups)
		}
	}
}

// providers.json with no such choice reads as before, one made is kept, and
// an older magpie, which doesn't know the field, reads the file still.
func TestHideGroupedSaved(t *testing.T) {
	groupedHome(t)
	b, err := os.ReadFile(Path())
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), `"hideGrouped": true`); n != 2 {
		t.Fatalf("hideGrouped is saved %d times, want 2: %s", n, b)
	}
	p, err := Find("one")
	if err != nil || !p.HideGrouped || p.Unlisted {
		t.Fatalf("read back %+v, %v", p, err)
	}
	// a hand edit set both: one is kept for groups, and none of its models
	// is said to be left out for the group it is in
	p.Unlisted = true
	if err := Save(*p); err != nil {
		t.Fatal(err)
	}
	if got := listedIDs(Catalog()); got != "auto/A auto/B" {
		t.Errorf("both set: %q", got)
	}
	if got := LeftToGroups(""); len(got) != 2 || got["one/A"] != nil || got["two/A"] == nil {
		t.Errorf("both set, one's models are left to %v", got)
	}
	p.Unlisted, p.HideGrouped = false, false
	if err := Save(*p); err != nil {
		t.Fatal(err)
	}
	if b, _ = json.Marshal(*p); strings.Contains(string(b), "hideGrouped") {
		t.Errorf("listed in full, yet written: %s", b)
	}
	if got := listedIDs(Catalog()); got != "auto/A auto/B one/A one/B one/C" {
		t.Errorf("listed in full, one's are %q", got)
	}
}

// Codex reaches its own sign-in's models without magpie, so its list keeps
// one that is in a group; another agent's leaves it to the group. The choice
// holds for an account as it does for a key's provider.
func TestHideGroupedCodexKeepsItsOwn(t *testing.T) {
	signIn(t)
	codex, ok := find(All(), "codex")
	if !ok {
		t.Fatal("no codex account")
	}
	codex.HideGrouped = true
	if err := Save(codex); err != nil {
		t.Fatal(err)
	}
	if codex, _ = find(All(), "codex"); !codex.HideGrouped {
		t.Fatal("hideGrouped lost on an account")
	}
	has := func(agent string) bool {
		shown, _ := CatalogFor(agent)
		return slices.ContainsFunc(shown, func(e Entry) bool { return e.ID == "codex/gpt-5.5" })
	}
	if !has("codex") || !has("pi") {
		t.Fatal("in no group, it isn't listed")
	}
	setGroup(t, Group{ID: "g", Name: "G", Members: []string{"codex/gpt-5.5"}})
	if !has("codex") {
		t.Error("codex isn't listed its own sign-in's model")
	}
	if has("pi") {
		t.Error("pi is listed a model a group in its list has")
	}
}

// BenchmarkCatalogHideGrouped is an agent's list with 50 providers of 70
// models, each on two of them (1,750 found groups), read as a poll does.
func BenchmarkCatalogHideGrouped(b *testing.B) {
	for _, hide := range []bool{false, true} {
		b.Run(fmt.Sprint("hide=", hide), func(b *testing.B) {
			groupedHome(b)
			for i := range 50 {
				var models []string
				for m := range 70 {
					models = append(models, fmt.Sprintf("m%d-%d", i/2, m))
				}
				if err := Save(Provider{ID: fmt.Sprintf("p%d", i), Name: fmt.Sprintf("P%d", i), Key: "k", Models: models, Chat: "http://127.0.0.1:9/v1", HideGrouped: hide}); err != nil {
					b.Fatal(err)
				}
			}
			Changed()
			CatalogOf("opencode")
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				CatalogOf("opencode")
			}
		})
	}
}
