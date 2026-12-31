package provider

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
)

func TestSimpleGroupCapabilities(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	entries := []Entry{
		{ID: "a/qwen", Model: "qwen", Name: "Qwen", Provider: &Provider{ID: "a"}, Context: 256000, Output: 64000, Images: true, Inputs: []string{"text", "image", "video"}, Efforts: []string{"low", "high"}},
		{ID: "b/qwen", Model: "qwen", Name: "Qwen", Provider: &Provider{ID: "b"}, Context: 1000000, Output: 32000, Inputs: []string{"text"}, Efforts: []string{"high", "max"}},
	}
	gs := groupsIn(entries)
	if len(gs) != 1 || !gs[0].Disabled || gs[0].Routing != Ordered || len(groupEntries(entries)) != 0 {
		t.Errorf("new model should require opt-in: %+v", gs)
	}
	if err := store(file{Groups: []Group{{ID: "auto-qwen", Members: []string{"a/qwen", "b/qwen"}, Context: 2000000, Output: 90000, Levels: []string{"ultra"}}}}); err != nil {
		t.Fatal(err)
	}
	got := groupEntries(entries)
	if len(got) != 1 || got[0].Context != 256000 || got[0].Output != 32000 || got[0].Images || !slices.Equal(got[0].Inputs, []string{"text"}) || !slices.Equal(got[0].Efforts, []string{"high"}) {
		t.Fatalf("published capabilities: %+v", got)
	}
	if entries[0].Context != 256000 || entries[1].Context != 1000000 || !entries[0].Images {
		t.Fatal("changed direct models")
	}
}

// What nothing says of a member is no limit on the group: it is told as
// what its other members say, or as unknown, never as the least there is.
func TestSimpleGroupUnknownCapabilities(t *testing.T) {
	isolate(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	yes, no := true, false
	said := func(sees *bool) Entry {
		return Entry{ID: "a/unheard-of", Model: "unheard-of", Provider: &Provider{ID: "a"}, Context: 256000, Output: 64000,
			Images: *sees, ImageInput: sees, Inputs: map[bool][]string{true: {"text", "image"}, false: {"text"}}[*sees], Reasoning: true, Efforts: []string{"low", "high"}}
	}
	unsaid := Entry{ID: "b/unheard-of", Model: "unheard-of", Provider: &Provider{ID: "b"}}
	if err := store(file{Groups: []Group{{ID: "auto-unheard-of", Members: []string{"a/unheard-of", "b/unheard-of"}}}}); err != nil {
		t.Fatal(err)
	}
	for _, sees := range []*bool{&yes, &no} {
		got := groupEntries([]Entry{said(sees), unsaid})
		if len(got) != 1 {
			t.Fatalf("groups: %+v", got)
		}
		e := got[0]
		if e.Context != 256000 || e.Output != 64000 || !e.Reasoning || !slices.Equal(e.Efforts, []string{"low", "high"}) {
			t.Errorf("a member nothing is known of narrowed the group: context %d, output %d, reasoning %v %v", e.Context, e.Output, e.Reasoning, e.Efforts)
		}
		// one that takes no images is enough for the group to take none;
		// one that does says nothing of the other
		in, _ := e.Modalities()
		if *sees && (e.Images || e.ImageInput != nil || in != nil) {
			t.Errorf("images %v %v, inputs %v, want unknown", e.Images, e.ImageInput, in)
		}
		if !*sees && (e.Images || e.ImageInput == nil || !slices.Equal(in, []string{"text"})) {
			t.Errorf("images %v %v, inputs %v, want text only", e.Images, e.ImageInput, in)
		}
	}
}

func TestSimpleGroupRoutingModes(t *testing.T) {
	for _, v := range []string{"fast", "drain", "pace-drain", "usage", "pace", "weight", "free", "cheap", "expiring", "free-cheap", "fit", "manual"} {
		if GroupRouting(v) {
			t.Errorf("retired routing still allowed: %s", v)
		}
	}
}

func TestSimpleGroupIdentity(t *testing.T) {
	isolate(t)
	for _, pair := range []struct {
		a, b  string
		match bool
	}{
		{"qwen", "vendor/qwen", true}, {"grok-4.7@256k", "grok-4.7", true},
		{"qwen-instruct", "qwen", false}, {"qwen-thinking", "qwen", false}, {"qwen-20261111", "qwen-20261010", false},
		{"qwen@20261111", "qwen", false}, {"qwen-261010", "qwen", false}, {"qwen-20261111", "vendor/qwen@20261111", true},
	} {
		entries := []Entry{{ID: "a/" + pair.a, Model: pair.a, Provider: &Provider{ID: "a"}}, {ID: "b/" + pair.b, Model: pair.b, Provider: &Provider{ID: "b"}}}
		found := sameModelGroups(entries, nil)
		if (len(found) == 1) != pair.match {
			t.Errorf("%s vs %s: %+v", pair.a, pair.b, found)
		}
		if len(found) == 1 && found[0].Spelled != "" && AutoGroupID(found[0].Spelled) != found[0].ID {
			t.Fatalf("group id doesn't round trip: %+v", found)
		}
	}
}
func TestSimpleGroupSavedSelection(t *testing.T) {
	isolate(t)
	entries := []Entry{}
	for _, id := range []string{"a", "b", "c"} {
		entries = append(entries, Entry{ID: id + "/x", Model: "x", Provider: &Provider{ID: id}})
	}
	entries = append(entries, Entry{ID: "b/y", Model: "y", Provider: &Provider{ID: "b"}})
	groups := sameModelGroups(entries, []Group{{ID: "auto-x", Members: []string{"a/x", "b/x"}, Keys: []string{"only"}, Accounts: []string{"a/work"}, Routing: "weight"}, {ID: "mixed", Members: []string{"a/x", "b/y"}}, {ID: "nested", Members: []string{"a/x", "group/mixed"}}})
	if len(groups) != 3 || !groups[1].Disabled || !groups[1].Incompatible || !groups[2].Incompatible {
		t.Fatalf("migration: %+v", groups)
	}
	g := groups[0]
	if g.Disabled || g.Routing != Ordered || !g.IsOff("c/x") || !slices.Equal(g.routes(), []string{"a/x", "b/x"}) {
		t.Fatalf("new provider received traffic: %+v", g)
	}
	saved, err := checkedSelection(g.ID, []string{"b/x", "a/x"}, nil, nil, groups)
	if err != nil || !slices.Equal(saved.Keys, g.Keys) || !slices.Equal(saved.Accounts, g.Accounts) || !saved.IsOff("c/x") {
		t.Fatalf("permissions changed: %+v / %v", saved, err)
	}
	yes := true
	if _, err := checkedSelection("mixed", nil, nil, &yes, groups); err == nil {
		t.Fatal("enabled a mixed group")
	}
}

// A group saved with rules, or with members kept for them, is dropped as
// the file is read, and gone from it with the next save.
func TestOldRuleGroupsAreDropped(t *testing.T) {
	isolate(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	for _, id := range []string{"a", "b"} {
		if err := Save(Provider{ID: id, Name: id, Key: "k", Chat: "https://" + id + ".invalid/v1", Models: []string{"x", "y"}}); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(Path())
	if err != nil {
		t.Fatal(err)
	}
	old := string(b[:strings.LastIndex(string(b), "}")]) + `, "groups": [
		{"id":"ruled","members":["a/x","b/x"],"rules":[{"use":"b/x","intent":"hard work"}],"classifier":"a/y"},
		{"id":"kept","members":["a/x","b/x"],"ruleOnly":["b/x"]},
		{"id":"auto-y","members":["a/y","b/y"],"rules":[]}]}`
	if err := os.WriteFile(Path(), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	on := map[string]bool{}
	for _, g := range Groups() {
		on[g.ID] = !g.Disabled
	}
	if _, ok := on["ruled"]; ok || !on["auto-y"] {
		t.Fatalf("groups: %v", on)
	}
	if _, ok := on["kept"]; ok {
		t.Fatalf("groups: %v", on)
	}
	turn := Rotate
	if err := ConfigureGroup("auto-y", nil, &turn, nil); err != nil {
		t.Fatal(err)
	}
	if b, err = os.ReadFile(Path()); err != nil || strings.Contains(string(b), "ruled") || strings.Contains(string(b), "ruleOnly") || !strings.Contains(string(b), "auto-y") {
		t.Fatalf("saved: %v %s", err, b)
	}
}

func TestSimpleGroupRetiredStrategy(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	if g := groupSettings(Group{Routing: "fast"}); g.Routing != Ordered {
		t.Errorf("group: %q", g.Routing)
	}
	for _, tc := range []struct {
		p    Provider
		want string
	}{
		{Provider{ID: "api", Key: "example", Routing: "fast"}, Ordered},
		{Provider{ID: "sub", Account: &Account{Agent: "test"}, Routing: "fast"}, ""},
		{Provider{ID: "api", Key: "example", Routing: ""}, ""},
		{Provider{ID: "api", Key: "example", Routing: Rotate}, Rotate},
	} {
		if got := normalize(tc.p).Routing; got != tc.want {
			t.Errorf("%s with %q: got %q, want %q", tc.p.ID, tc.p.Routing, got, tc.want)
		}
	}
}

func TestSimpleGroupsRespectMediaPicks(t *testing.T) {
	isolate(t)
	const image = "nano-banana-pro"
	for _, id := range []string{"studio", "infra"} {
		p := Provider{ID: id, Name: id, Chat: "https://" + id + ".invalid/v1", Key: "test", Models: []string{"qwen"}}
		if id == "studio" {
			p.HiddenDrawers = []string{"models/" + image, "models/gemini-3-pro-image"}
			p.HiddenVideomakers = []string{"movie"}
			p.HiddenAPIModels = []string{"embedding", "speech"}
		}
		if err := Save(p); err != nil {
			t.Fatal(err)
		}
		prefix := map[string]string{"studio": "models/", "infra": "google/"}[id]
		if err := catalog.SaveLive(id, p.Chat, []catalog.Model{
			{ID: "qwen"}, {ID: prefix + image, Draws: true}, {ID: prefix + "gemini-3-pro-image", Draws: true},
			{ID: "other-image", Draws: true},
			{ID: "movie", Films: true}, {ID: "embedding", Serves: catalog.ServesEmbedding}, {ID: "speech", Serves: catalog.ServesSpeech},
		}); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for _, g := range Groups() {
		ids = append(ids, g.ID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"auto-other-image", "auto-qwen"}) {
		t.Fatalf("offered %v, want only the two models checked on both providers", ids)
	}
	on := true
	if err := ConfigureGroup("auto-nano-banana-pro", nil, nil, &on); err == nil {
		t.Fatal("enabled a group after a provider unticked its model")
	}
}

func TestSimpleGroupMediaUntickedAfterSave(t *testing.T) {
	isolate(t)
	const image = "nano-banana-pro"
	var first Provider
	for _, id := range []string{"studio", "infra"} {
		p := Provider{ID: id, Name: id, Key: "test", Chat: "https://" + id + ".invalid/v1"}
		if id == "studio" {
			first = p
		}
		if err := Save(p); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive(id, p.Chat, []catalog.Model{{ID: image, Draws: true}}); err != nil {
			t.Fatal(err)
		}
	}
	on := true
	if err := ConfigureGroup(AutoGroupID(image), nil, nil, &on); err != nil {
		t.Fatal(err)
	}
	first.HiddenDrawers = []string{image}
	if err := Save(first); err != nil {
		t.Fatal(err)
	}
	if gs := Groups(); len(gs) != 0 {
		t.Errorf("a single remaining provider was offered as a group: %s", gs[0].ID)
	}
	if _, _, ok := FindDrawingGroup("auto/"+image, func(Provider, string) bool { return true }); ok {
		t.Error("unticked image still routable via group")
	}
	first.HiddenDrawers = nil
	if err := Save(first); err != nil {
		t.Fatal(err)
	}
	if gs := Groups(); len(gs) != 1 || gs[0].Disabled {
		t.Error("reselecting the model lost the saved group")
	}
}

func TestSimpleGroupMediaSelectionKeepsRestrictions(t *testing.T) {
	isolate(t)
	for _, id := range []string{"a", "b", "c", "d"} {
		p := Provider{ID: id, Name: id, Key: "test", Chat: "https://" + id + ".invalid/v1"}
		if id == "a" {
			p.HiddenDrawers = []string{"art", "unrelated"}
		}
		if err := Save(p); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive(id, p.Chat, []catalog.Model{{ID: "art", Draws: true}, {ID: "unrelated", Draws: true}}); err != nil {
			t.Fatal(err)
		}
	}
	groups := sameModelGroups(nil, []Group{
		{ID: "auto-art", Members: []string{"a/art", "b/art", "c/art"}, Off: []string{"c/art"}, Keys: []string{"only"}},
		{ID: "mixed", Members: []string{"a/unrelated", "b/art", "c/art"}},
	})
	if g := groups[0]; g.Disabled || !slices.Equal(g.routes(), []string{"b/art"}) || !slices.Equal(g.Keys, []string{"only"}) || slices.Contains(g.Members, "a/art") || !g.IsOff("d/art") {
		t.Errorf("wrong membership: %+v", g)
	}
	if g := groups[1]; !g.Incompatible || !g.Disabled {
		t.Fatalf("unticking a model reactivated an incompatible group: %s", g.ID)
	}
}

// A group that is on goes on with the others when one of its members can't
// be asked, whatever took it away; it can still be changed, and the member
// is in its place again once it is back.
func TestSimpleGroupGoesOnWithoutAMember(t *testing.T) {
	member := func(id string, models ...string) Provider {
		return Provider{ID: id, Name: id, Key: "k", Chat: "https://" + id + ".invalid/v1", Models: models}
	}
	for name, tc := range map[string]struct{ goes, back func() error }{
		"its provider is removed":      {func() error { return Delete("a") }, func() error { return Save(member("a", "x")) }},
		"its provider drops the model": {func() error { return Save(member("a", "y")) }, func() error { return Save(member("a", "x")) }},
		"its vendor retires the model": {func() error { Retire("a", "x"); return nil }, func() error { Unretire("a", "x"); return nil }},
	} {
		t.Run(name, func(t *testing.T) {
			isolate(t)
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CONFIG_HOME", "")
			do := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			routed := func(want ...string) {
				t.Helper()
				g, ms, ok := FindGroup("auto/x")
				var got []string
				for _, m := range ms {
					got = append(got, m.ID)
				}
				if !ok || g.Disabled || !slices.Equal(got, want) {
					t.Fatalf("auto/x: found %v, off %v, routes to %v, want %v", ok, g.Disabled, got, want)
				}
				if !slices.ContainsFunc(Catalog(), func(e Entry) bool { return e.ID == "auto/x" }) {
					t.Fatal("auto/x is no longer among the models agents are offered")
				}
			}
			do(Save(member("a", "x")))
			do(Save(member("b", "x")))
			do(SwitchGroup("auto-x", true))
			routed("a/x", "b/x")
			do(tc.goes())
			routed("b/x")
			do(SwitchGroup("auto-x", false))
			do(SwitchGroup("auto-x", true))
			rotate := Rotate
			do(ConfigureGroup("auto-x", nil, &rotate, nil))
			routed("b/x")
			do(tc.back())
			routed("a/x", "b/x")
		})
	}
}
