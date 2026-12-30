package provider

import (
	"maps"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

// renamesTold swaps the OnRename hooks for one that records what it is
// told, for the test.
func renamesTold(t *testing.T) *[][2]string {
	t.Helper()
	old := renameHooks
	var told [][2]string
	renameHooks = []func(from, to string) error{func(from, to string) error {
		told = append(told, [2]string{from, to})
		return nil
	}}
	t.Cleanup(func() { renameHooks = old })
	return &told
}

// pickedOnRelay4 points every setting that picks or lists a provider by
// its id at relay4, beside picks of another provider's that stay.
func pickedOnRelay4(s *settings.Settings) {
	for _, p := range []*string{
		&s.AgySubagentModel, &s.DesktopSubagentModel, &s.DshCompactModel,
	} {
		*p = "relay4/m1"
	}
	s.TrayUsages = []string{"relay4", "relay4|me@example.com", "other|x"}
	s.TrayUsage = "relay4"
	s.UsageCardsHidden = []string{"relay4|plan", "relay4|me@example.com|balance"}
	s.UsageOrder = []string{"other", "relay4"}
	s.TrayWindows = map[string][]string{"relay4": {"5h"}, "other": {"7d"}}
	s.AgentContexts = map[string]map[string]int{"codex": {"relay4/m1": 100000, "relay4/*": 200000, "group/fast": 50000, "*": 300000}}
	s.UsageBound = map[string]string{"relay4": "other", "quota-src": "relay4"}
	s.UsageCleared = []settings.UsageClear{{Provider: "relay4", Model: "m1", At: 1}, {Provider: "other", At: 2}}
	s.ProviderGroups = []settings.ProviderGroup{{ID: "g1", Name: "Relays", Members: []string{"other", "relay4"}, Folded: true},
		{ID: "g2", Name: "Rule", Match: "relay", Out: []string{"relay4", "x"}}}
}

// wantOnRelay5 checks every setting pickedOnRelay4 wrote names relay5 now,
// and the other provider's are as they were.
func wantOnRelay5(t *testing.T, s settings.Settings) {
	t.Helper()
	for name, got := range map[string]string{
		"AgySubagentModel":     s.AgySubagentModel,
		"DesktopSubagentModel": s.DesktopSubagentModel, "DshCompactModel": s.DshCompactModel,
	} {
		if got != "relay5/m1" {
			t.Errorf("%s = %q, want relay5/m1", name, got)
		}
	}
	check := func(name string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	check("TrayUsages", s.TrayUsages, []string{"relay5", "relay5|me@example.com", "other|x"})
	check("TrayUsage", s.TrayUsage, "relay5")
	check("UsageCardsHidden", s.UsageCardsHidden, []string{"relay5|plan", "relay5|me@example.com|balance"})
	check("UsageOrder", s.UsageOrder, []string{"other", "relay5"})
	check("TrayWindows", s.TrayWindows, map[string][]string{"relay5": {"5h"}, "other": {"7d"}})
	check("AgentContexts", s.AgentContexts, map[string]map[string]int{"codex": {"relay5/m1": 100000, "relay5/*": 200000, "group/fast": 50000, "*": 300000}})
	check("UsageBound", s.UsageBound, map[string]string{"relay5": "other", "quota-src": "relay5"})
	check("UsageCleared", s.UsageCleared, []settings.UsageClear{{Provider: "relay5", Model: "m1", At: 1}, {Provider: "other", At: 2}})
	// taken out of a rule's group by hand, it stays out under its new id
	check("ProviderGroups", s.ProviderGroups, []settings.ProviderGroup{{ID: "g1", Name: "Relays", Members: []string{"other", "relay5"}, Folded: true},
		{ID: "g2", Name: "Rule", Match: "relay", Out: []string{"relay5", "x"}}})
}

func TestRenameMovesEveryProviderRef(t *testing.T) {
	isolate(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	told := renamesTold(t)
	if err := Save(Provider{ID: "relay4", Name: "Relay 4", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1", "m2"}}); err != nil {
		t.Fatal(err)
	}
	s := settings.Load()
	pickedOnRelay4(&s)
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	if err := Rename("relay4", "relay5"); err != nil {
		t.Fatal(err)
	}
	wantOnRelay5(t, settings.Load())
	if want := [][2]string{{"relay4", "relay5"}}; !slices.Equal(*told, want) {
		t.Errorf("hooks told %v, want %v", *told, want)
	}
}

// What a rename before #8934 left on the old id is healed at start: the
// provider's Was says what it was, and every setting picked by it names
// the id it has now. A key under the new id set since is the one kept.
// Nothing stale, nothing is written.
func TestHealRenamedMovesWhatARenameLeft(t *testing.T) {
	isolate(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := Save(Provider{ID: "relay4", Name: "Relay 4", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1", "m2"}}); err != nil {
		t.Fatal(err)
	}
	if err := Rename("relay4", "relay5"); err != nil {
		t.Fatal(err)
	}
	if got := Renamed(); !maps.Equal(got, map[string]string{"relay4": "relay5"}) {
		t.Fatalf("Renamed = %v", got)
	}
	// the settings as a magpie before this left them
	s := settings.Load()
	pickedOnRelay4(&s)
	s.TrayWindows["relay5"] = []string{"7d"} // set since, under the new id
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	told := renamesTold(t)
	if err := HealRenamed(); err != nil {
		t.Fatal(err)
	}
	got := settings.Load()
	if w := got.TrayWindows["relay5"]; !slices.Equal(w, []string{"7d"}) {
		t.Errorf("the new id's own windows were written over: %v", w)
	}
	got.TrayWindows["relay5"] = []string{"5h"}
	wantOnRelay5(t, got)
	if want := [][2]string{{"relay4", "relay5"}}; !slices.Equal(*told, want) {
		t.Errorf("hooks told %v, want %v", *told, want)
	}

	fi, err := os.Stat(settings.Path())
	if err != nil {
		t.Fatal(err)
	}
	if err := HealRenamed(); err != nil {
		t.Fatal(err)
	}
	if again, err := os.Stat(settings.Path()); err != nil || !again.ModTime().Equal(fi.ModTime()) {
		t.Errorf("settings written with nothing to move: %v", err)
	}
}
