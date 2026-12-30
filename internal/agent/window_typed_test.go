package agent

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
)

// A window the user typed is the one Codex and Claude Code run to (#1809,
// a DeepSeek V4.1 Flash group set to 500K): a routing group's own size, or
// one set on the provider for a model, isn't cut to magpie's default
// working window (272K, which Codex ran to 95% of: ~258K). Codex is told
// it as its context_window, on disk and in the gateway's list, with no
// auto_compact_token_limit; Claude Code is handed no CLAUDE_CODE_AUTO_COMPACT_
// WINDOW, so it runs to the CLAUDE_CODE_MAX_CONTEXT_TOKENS it is told. A
// model whose window nobody typed keeps the default, and a size typed in
// Settings (Compact at) still comes before a typed window.
func TestTypedWindowReachesCodexAndClaudeCode(t *testing.T) {
	home := syncHome(t)
	catalog.Changed = SyncCatalog
	t.Cleanup(func() { catalog.Changed = nil })
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(provider.Save(provider.Provider{ID: "ds", Name: "DS", Key: "k", Chat: "http://127.0.0.1:1/v1",
		Models: []string{"flash", "pro"}, Contexts: map[string]int{"pro": 400000}}))
	must(catalog.SaveLive("ds", "http://127.0.0.1:1/v1", []catalog.Model{{ID: "flash", Context: 1000000}, {ID: "pro", Context: 1000000}}))
	must(provider.SaveGroup(provider.Group{ID: "flash", Name: "Flash", Members: []string{"ds/flash"}, Context: 500000}))

	must(codex(home).Fields[0].Set("group/flash"))
	type window struct{ context, compact int }
	onDisk := func() map[string]window {
		t.Helper()
		var got struct {
			Models []struct {
				Slug    string `json:"slug"`
				Context int    `json:"context_window"`
				Compact int    `json:"auto_compact_token_limit"`
			} `json:"models"`
		}
		raw := readFile(filepath.Join(home, ".codex", "megapie-models.json"))
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("%v: %s", err, raw)
		}
		out := map[string]window{}
		for _, m := range got.Models {
			out[m.Slug] = window{m.Context, m.Compact}
		}
		return out
	}
	listed := func() map[string]int {
		out := map[string]int{}
		for _, m := range provider.CodexListed() {
			out[m.ID] = m.Compact
		}
		return out
	}
	expect := func(what string, want map[string]window, compacts map[string]int) {
		t.Helper()
		got := onDisk()
		for slug, w := range want {
			if got[slug] != w {
				t.Errorf("%s: on disk %s is told %+v; want %+v", what, slug, got[slug], w)
			}
		}
		l := listed()
		for id, n := range compacts {
			if l[id] != n {
				t.Errorf("%s: the gateway's list compacts %s at %d; want %d", what, id, l[id], n)
			}
		}
	}
	expect("typed windows", map[string]window{
		"group/flash": {500000, 0},       // the group's own size
		"ds/pro":      {400000, 0},       // the provider's for the model
		"ds/flash":    {1000000, 272000}, // nobody typed it: the default
	}, map[string]int{"group/flash": 500000, "ds/pro": 400000, "ds/flash": 0})

	path := filepath.Join(home, ".claude", "settings.json")
	writeFile(t, path, `{}`)
	a := claude(home)
	env := func(k string) string { v, _ := edit.GetJSON(path, "env."+k); return v }
	// /model offers ds/pro, 400K, below the group's 500K, so Claude Code
	// is told the largest and each runs to its own there (#4509)
	must(a.Field("model").Set("group/flash"))
	if c, w := claudeRunsAt(path, "group/flash"), env(claudeContextEnv); c != "500000" || w != "1000000" {
		t.Errorf("Claude Code on the group: compact %q, window %q; want 500000 and 1000000", c, w)
	}
	// beside syncHome's 200K relay models in /model, the same
	must(a.Field("model").Set("ds/pro"))
	if c, w := claudeRunsAt(path, "ds/pro"), env(claudeContextEnv); c != "400000" || w != "1000000" {
		t.Errorf("Claude Code on ds/pro: compact %q, window %q; want 400000 and 1000000", c, w)
	}
	must(a.Field("model").Set("ds/flash"))
	if c := claudeRunsAt(path, "ds/flash"); c != "272000" {
		t.Errorf("Claude Code on ds/flash: compact %q; want the default 272000", c)
	}

	// a size the user typed in Settings comes first
	must(provider.SetCompactAt(300000))
	SyncCatalog()
	expect("Compact at 300K", map[string]window{
		"group/flash": {500000, 300000},
		"ds/pro":      {400000, 300000},
	}, map[string]int{"group/flash": 0, "ds/pro": 0})
	must(a.Field("model").Set("group/flash"))
	if c := claudeRunsAt(path, "group/flash"); c != "300000" {
		t.Errorf("Claude Code on the group with Compact at 300K: %q", c)
	}
}

// Osal on Discord: a routing group that names no size of its own is told
// its largest member's window, and when the user typed that one (872K on
// the provider for GPT-6 Astra, its most) Codex and Claude run to it
// whole, as for a group following its smallest member (#2224), not to
// magpie's default 272K (Codex showed "258k", 95% of it). A group whose
// largest member's window nobody typed keeps the default, even with a
// typed member smaller than it.
func TestLargestMemberTypedWindow(t *testing.T) {
	home, path := desktopWindowSandbox(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(provider.Save(provider.Provider{ID: "w", Name: "W", Key: "k", Chat: "http://127.0.0.1:1/v1",
		Models: []string{"astra"}, Contexts: map[string]int{"astra": 872000}}))
	must(catalog.SaveLive("w", "http://127.0.0.1:1/v1", []catalog.Model{{ID: "astra", Context: 272000}}))
	must(provider.SaveGroup(provider.Group{ID: "ultra", Name: "Ultra", Members: []string{"w/astra", "v/gpt"}}))
	must(provider.SaveGroup(provider.Group{ID: "loose", Name: "Loose", Members: []string{"w/astra", "v/glm"}}))

	// Codex: the gateway's list, and its context_window on disk
	must(codex(home).Fields[0].Set("group/ultra"))
	compacts := map[string]int{}
	for _, m := range provider.CodexListed() {
		compacts[m.ID] = m.Compact
	}
	for id, want := range map[string]int{"group/ultra": 872000, "group/loose": 0} {
		if compacts[id] != want {
			t.Errorf("Codex: the gateway's list compacts %s at %d; want %d", id, compacts[id], want)
		}
	}
	var disk struct {
		Models []struct {
			Slug    string `json:"slug"`
			Context int    `json:"context_window"`
			Compact int    `json:"auto_compact_token_limit"`
		} `json:"models"`
	}
	raw := readFile(filepath.Join(home, ".codex", "megapie-models.json"))
	must(json.Unmarshal([]byte(raw), &disk))
	for _, m := range disk.Models {
		want := map[string][2]int{"group/ultra": {872000, 0}, "group/loose": {1000000, 272000}}
		if w, ok := want[m.Slug]; ok && [2]int{m.Context, m.Compact} != w {
			t.Errorf("Codex: on disk %s is told %d (compacting at %d); want %v", m.Slug, m.Context, m.Compact, w)
		}
	}

	// Claude Code: no compaction window for the typed one
	cpath := filepath.Join(home, ".claude", "settings.json")
	a := claude(home)
	env := func(k string) string { v, _ := edit.GetJSON(cpath, "env."+k); return v }
	// beside gpt's 272K in /model: the largest told, each its own (#4509)
	must(a.Field("model").Set("group/ultra"))
	if c, w := claudeRunsAt(cpath, "group/ultra"), env(claudeContextEnv); c != "872000" || w != "1000000" {
		t.Errorf("Claude Code on the group: compact %q, window %q; want 872000 and 1000000", c, w)
	}
	must(a.Field("model").Set("group/loose"))
	if c := claudeRunsAt(cpath, "group/loose"); c != "272000" {
		t.Errorf("Claude Code on the loose group: compact %q; want the default 272000", c)
	}

	// Claude Desktop: the typed group's own autoCompactWindow; the
	// other, told its 1M member's window, is shown by Desktop's 1M entry
	// and runs to that 1M (TestClaudeDesktop1MEntryRunsTo1M)
	must(claudeDesktop(home).Field("provider").Set("megapie"))
	ids := map[string]string{}
	for _, e := range provider.Catalog() {
		ids[e.ID] = gateway.DesktopID(e)
	}
	if v, _ := edit.GetJSON(path, "autoCompactWindow"); v != "272000" {
		t.Errorf("Claude Desktop: top-level autoCompactWindow %q; want 272000", v)
	}
	for id, want := range map[string]string{"group/ultra": "872000", "group/loose": "1000000"} {
		if v, _ := edit.GetJSON(path, budgetPath(ids[id])); v != want {
			t.Errorf("Claude Desktop: %s (%s) compacts at %q; want %q", id, ids[id], v, want)
		}
	}
}
