package library

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pluginProjects is a sandbox with the acme-kit plugin in the library,
// given to no agent user-wide, and two projects.
func pluginProjects(t *testing.T) (h, a, b string) {
	t.Helper()
	h = sandbox(t)
	pluginAgents(t, h)
	src := filepath.Join(t.TempDir(), "acme")
	writePlugin(t, src)
	ok(t)(InstallPlugins(src, nil, []string{}))
	a, b = filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	for _, d := range []string{a, b} {
		gitInit(t, d)
		ok(t)(AddProject(d))
	}
	return
}

func there(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("%s: %v", path, err)
	}
}

// A plugin given to a project (jinpwng on X) puts each of its parts where
// each agent reads a project's own, in that agent's shape, and nowhere
// else; taken out, all of it comes out again, the files magpie made too.
func TestProjectPluginEachPartInTheProject(t *testing.T) {
	h, a, b := pluginProjects(t)
	res := ok(t)(ProjectPlugin(a, "acme-kit", []string{"claude", "codex", "pi"}))
	if len(res.Problems) > 0 {
		t.Fatalf("problems: %+v", res.Problems)
	}
	for _, rel := range []string{".claude/skills/tdd", ".agents/skills/tdd"} {
		there(t, filepath.Join(a, rel))
	}
	for _, rel := range []string{".mcp.json", ".codex/config.toml", ".pi/mcp.json"} {
		gone(t, filepath.Join(a, rel))
	}
	gone(t, filepath.Join(a, ".codex/hooks.json"))
	// nothing user-wide, nothing in the other project
	if got := read(t, filepath.Join(h, ".claude/settings.json")); strings.Contains(got, "echo done") {
		t.Errorf("the user-wide settings got the plugin's hooks:\n%s", got)
	}
	for _, p := range []string{filepath.Join(h, ".claude/skills/tdd"), filepath.Join(h, ".codex/hooks.json"), filepath.Join(h, ".claude/agents/reviewer.md")} {
		gone(t, p)
	}
	for _, rel := range []string{".claude", ".codex", ".agents", ".pi", ".mcp.json"} {
		gone(t, filepath.Join(b, rel))
	}
	// kept out of git
	g, _ := gitOf(a)
	ex := read(t, filepath.Join(g.Common, "info", "exclude"))
	for _, rel := range []string{".agents/skills/tdd", ".claude/skills/tdd"} {
		if !strings.Contains(ex, "/"+rel+"\n") {
			t.Errorf("%s isn't in info/exclude:\n%s", rel, ex)
		}
	}
	v := View0(t)
	if len(v.Projects) != 2 || len(v.Projects[0].Plugins["acme-kit"])+len(v.Projects[1].Plugins["acme-kit"]) != 3 {
		t.Errorf("the page's projects: %+v", v.Projects)
	}

	res = ok(t)(ProjectPlugin(a, "acme-kit", nil))
	if len(res.Problems) > 0 {
		t.Fatalf("problems taking it out: %+v", res.Problems)
	}
	for _, rel := range []string{".claude", ".codex", ".agents", ".pi", ".mcp.json"} {
		gone(t, filepath.Join(a, rel))
	}
}

// Taking a plugin out of a project takes out only what magpie wrote for
// it: the user's own entries and files in the same files stay, one of the
// plugin's the user edited since stays as they left it, and a skill the
// project has of its own stays though the plugin had it too.
func TestProjectPluginWithdrawLeavesTheUsers(t *testing.T) {
	_, a, _ := pluginProjects(t)
	write(t, filepath.Join(a, ".claude/settings.local.json"), `{
  // mine
  "permissions": {"allow": ["Bash(ls)"]},
  "hooks": {"Stop": [{"hooks": [{"type": "command", "command": "echo mine"}]}]}
}
`)
	write(t, filepath.Join(a, ".mcp.json"), `{"mcpServers":{"mine":{"command":"mine"}}}`)
	ok(t)(ProjectSkill(a, "tdd", []string{"claude"}))
	ok(t)(ProjectPlugin(a, "acme-kit", []string{"claude", "codex"}))
	settings := filepath.Join(a, ".claude/settings.local.json")
	got := read(t, settings)
	if !strings.Contains(got, "echo mine") || strings.Contains(got, "echo done") {
		t.Fatalf("settings.local.json:\n%s", got)
	}
	rev := filepath.Join(a, ".claude/agents/reviewer.md")
	write(t, rev, "Also check the tests.\n")

	res := ok(t)(ProjectPlugin(a, "acme-kit", []string{}))
	if len(res.Problems) > 0 {
		t.Fatalf("problems: %+v", res.Problems)
	}
	got = read(t, settings)
	for _, want := range []string{"// mine", "Bash(ls)", "echo mine"} {
		if !strings.Contains(got, want) {
			t.Errorf("settings.local.json lost %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "lint.sh") || strings.Contains(got, "compacting") {
		t.Errorf("the plugin's other hooks stayed:\n%s", got)
	}
	if !strings.Contains(read(t, rev), "Also check the tests.") {
		t.Error("the edited subagent was taken away")
	}
	there(t, filepath.Join(a, ".claude/skills/tdd"))
	gone(t, filepath.Join(a, ".agents/skills/tdd"))
	gone(t, filepath.Join(a, ".codex/agents/reviewer.toml"))
	gone(t, filepath.Join(a, ".codex/hooks.json"))
	mcp := read(t, filepath.Join(a, ".mcp.json"))
	if !strings.Contains(mcp, `"mine"`) || strings.Contains(mcp, "acme-db") {
		t.Errorf(".mcp.json:\n%s", mcp)
	}
	// nothing left of magpie's records of the hooks
	l := loadT(t)
	if p := l.project(a); p == nil || len(p.Plugins) > 0 {
		t.Errorf("records left: %+v", p)
	}
}

// A plugin turned off gives a project nothing while it is off, and one
// removed from the library leaves every project it was in.
func TestProjectPluginFollowsTheLibrary(t *testing.T) {
	_, a, _ := pluginProjects(t)
	ok(t)(ProjectPlugin(a, "acme-kit", []string{"claude"}))
	there(t, filepath.Join(a, ".claude/skills/tdd"))
	ok(t)(PluginOn("acme-kit", false))
	for _, rel := range []string{".claude", ".mcp.json"} {
		gone(t, filepath.Join(a, rel))
	}
	ok(t)(PluginOn("acme-kit", true))
	there(t, filepath.Join(a, ".claude/skills/tdd"))
	ok(t)(RemovePlugin("acme-kit"))
	for _, rel := range []string{".claude", ".mcp.json"} {
		gone(t, filepath.Join(a, rel))
	}
	if p := loadT(t).project(a); p == nil || len(p.Plugins) > 0 {
		t.Errorf("the project still has it: %+v", p)
	}
}

func loadT(t *testing.T) *Library {
	t.Helper()
	l, err := load()
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// What the project's own files give agents is listed apart from what magpie
// placed, read-only (#7245, #7247): a hook, skill and subagent the
// folder had before, and none of magpie's.
func TestProjectOwnResources(t *testing.T) {
	_, a, _ := pluginProjects(t)
	write(t, filepath.Join(a, ".claude/settings.json"), `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "echo shared"}]}]}}`)
	write(t, filepath.Join(a, ".claude/settings.local.json"), `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "echo mine"}]}]}}`)
	write(t, filepath.Join(a, ".mcp.json"), `{"mcpServers": {"theirs": {"url": "https://x.test/mcp?key=SECRET"}}}`)
	write(t, filepath.Join(a, ".claude/skills/own/SKILL.md"), "---\nname: own\ndescription: Mine.\n---\nbody\n")
	write(t, filepath.Join(a, ".claude/agents/rev.md"), "---\nname: rev\ndescription: Reviews.\n---\nbody\n")
	own := View0(t).Projects[0].Own
	if own["servers"] != nil {
		t.Errorf("own servers %+v", own["servers"])
	}
	if b, _ := json.Marshal(own); strings.Contains(string(b), "SECRET") {
		t.Errorf("a credential went in the view: %s", b)
	}
	if len(own["skills"]) != 1 || own["skills"][0].Name != "own" || own["skills"][0].Description != "Mine." {
		t.Errorf("own skills %+v", own["skills"])
	}
	if len(own["subagents"]) != 0 {
		t.Errorf("retired subagents listed: %v", own)
	}
}
