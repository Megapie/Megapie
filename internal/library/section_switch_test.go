package library

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/library/sections"
	"github.com/yetone/magpie/internal/pluginrt"
)

// sectionsOff closes these sections of the Library and opens the others, as
// their switches do.
func sectionsOff(t *testing.T, off string) {
	t.Helper()
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config:\n      disabled: \""+off+"\"\n")
	if err := ApplySections(sections.Current()); err != nil {
		t.Fatal(err)
	}
}

// probePlugin is a plugin with the skill look and the server docs, which
// runs command.
func probePlugin(t *testing.T, h, command string) string {
	t.Helper()
	dir := filepath.Join(h, "kit/probe")
	write(t, filepath.Join(dir, ".claude-plugin/plugin.json"), `{"name":"probe","version":"1.0.0"}`)
	skill(t, filepath.Join(dir, "skills/look"), "look", "Look first")
	write(t, filepath.Join(dir, ".mcp.json"), `{"mcpServers":{"docs":{"command":"`+command+`"}}}`)
	return dir
}

func TestInstructionsAloneLeaveNativePluginsOut(t *testing.T) {
	nativeCodexHome(t)
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config:\n      disabled: mcp,skills,plugins\n")
	if got := ReadNative(); got == nil || len(got) != 0 {
		t.Fatalf("instructions alone listed %d native plugins", len(got))
	}
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config:\n      disabled: mcp,plugins\n")
	got := ReadNative()
	if len(partsOf(nativeOf(t, got, "codex", "chrome"), "skill")) == 0 {
		t.Fatal("missing native skill")
	}
	for _, p := range got {
		for _, part := range p.Parts {
			if part.Kind != "skill" {
				t.Fatalf("skills alone exposed %s", part.Kind)
			}
		}
	}
}

func TestLibrarySectionProjectReads(t *testing.T) {
	dir := filepath.Join(sandbox(t), "project")
	skill(t, filepath.Join(dir, ".claude/skills/project-only"), "project-only", "From project")
	ok(t)(AddProject(dir))
	text := "Only the Instructions view needs this."
	ok(t)(ProjectInstructions(dir, ProjectInstr{Text: &text}))
	for _, tc := range []struct {
		off       string
		wantText  bool
		wantSkill bool
	}{
		{"mcp,skills,plugins", true, false},
		{"instructions,mcp,plugins", false, true},
		{"instructions,skills,plugins", false, false},
		{"", true, true},
	} {
		write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config:\n      disabled: \""+tc.off+"\"\n")
		for _, read := range []func([]Problem) (*View, error){Glance, Read} {
			v, err := read(nil)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.wantText && !tc.wantSkill {
				if len(v.Projects) != 0 {
					t.Errorf("MCP alone read %d projects", len(v.Projects))
				}
				continue
			}
			if len(v.Projects) != 1 {
				t.Fatalf("disabled %s: got %d projects", tc.off, len(v.Projects))
			}
			p := v.Projects[0]
			if (p.Instr == text) != tc.wantText || (len(p.Own["skills"]) > 0) != tc.wantSkill {
				t.Errorf("disabled %s: got project instructions %t and %d own skills", tc.off, p.Instr != "", len(p.Own["skills"]))
			}
		}
	}
	v, err := ReadMCP(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Projects) != 0 {
		t.Error("an MCP-only save read project data")
	}
}

func TestDisabledSkillsSkipUpdateRead(t *testing.T) {
	sandbox(t)
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config: {disabled: skills}\n")
	write(t, path(), "{")
	if _, err := AutoUpdateTick(time.Now()); err != nil {
		t.Errorf("disabled updater read the library: %v", err)
	}
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n    enabled: true\n")
	if _, err := AutoUpdateTick(time.Now()); err == nil {
		t.Error("enabled updater ignored an unreadable library")
	}
}

// An agent's instructions file that can't be read is a sync's problem while
// Instructions is open, and none of its business while it is closed.
func TestClosedInstructionsAreNotRead(t *testing.T) {
	h := sandbox(t)
	text := "Be brief."
	ok(t)(SaveInstructions(InstructionsChange{Shared: &text, Agents: []string{"codex"}}))
	sectionsOff(t, "instructions")
	if err := os.Mkdir(filepath.Join(h, ".codex/AGENTS.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	ok(t)(Sync())
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n")
	res, err := Sync()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(res.Problems, func(p Problem) bool { return p.Agent == "codex" && p.What == "instructions" }) {
		t.Errorf("open, the sync says %+v", res.Problems)
	}
}

func TestLibraryStopsDistributing(t *testing.T) {
	h := sandbox(t)
	codex := filepath.Join(h, ".codex/config.toml")
	claude := filepath.Join(h, ".claude.json")
	rules := filepath.Join(h, ".codex/AGENTS.md")
	write(t, codex, "[mcp_servers.private]\ncommand = \"own\"\n")
	write(t, claude, `{"mcpServers":{"private":{"command":"own"}}}`)
	write(t, rules, "my notes\n")
	shared := "shared notes"
	ok(t)(SaveInstructions(InstructionsChange{Shared: &shared, Agents: []string{"codex"}}))
	ok(t)(SaveServer("", Server{Name: "managed", Transport: "stdio", Command: "my-server", Agents: []string{"codex", "claude"}}))
	check := func(mcp, instr bool) {
		t.Helper()
		for _, p := range []string{codex, claude} {
			s := read(t, p)
			if strings.Contains(s, "managed") != mcp || !strings.Contains(s, "private") || !strings.Contains(s, "own") {
				t.Errorf("MCP on=%v %s: %s", mcp, p, s)
			}
		}
		if s := read(t, rules); strings.Contains(s, shared) != instr || !strings.Contains(s, "my notes") {
			t.Errorf("instructions on=%v: %s", instr, s)
		}
	}
	check(true, true)
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config:\n      disabled: mcp\n")
	ok(t)(Sync())
	check(false, true)
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config:\n      disabled: instructions\n")
	ok(t)(Sync())
	check(true, false)
	if err := os.Remove(pluginrt.Path()); err != nil {
		t.Fatal(err)
	}
	ok(t)(Sync())
	check(true, true)
}

func TestLibraryDisableWithSkillsAndProject(t *testing.T) {
	h := sandbox(t)
	src := filepath.Join(h, "src")
	skill(t, filepath.Join(src, "reports"), "reports", "Run reports")
	skill(t, filepath.Join(h, ".codex/skills/own"), "own", "Unmanaged")
	ok(t)(InstallSkills(src, []string{"reports"}, []string{"codex", "claude"}))
	ok(t)(SaveServer("", Server{Name: "projectdemo", Transport: "stdio", Command: "my-server", Agents: []string{"codex"}}))
	project := filepath.Join(h, "project")
	write(t, filepath.Join(project, ".mcp.json"), `{"mcpServers":{"manual":{"command":"personal"}}}`)
	ok(t)(AddProject(project))
	check := func(mcp, skills bool) {
		t.Helper()
		for _, folder := range []string{".codex", ".claude"} {
			_, err := os.Stat(filepath.Join(h, folder, "skills/reports/SKILL.md"))
			if (err == nil) != skills || err != nil && !os.IsNotExist(err) {
				t.Errorf("%s distributed skill want %v, err %v", folder, skills, err)
			}
		}
		if s := read(t, filepath.Join(h, ".codex/skills/own/SKILL.md")); !strings.Contains(s, "Unmanaged") {
			t.Errorf("own skill changed: %s", s)
		}
		b, _ := os.ReadFile(filepath.Join(h, ".codex/config.toml"))
		if strings.Contains(string(b), "projectdemo") != mcp {
			t.Errorf("global MCP want %v: %s", mcp, b)
		}
		if s := read(t, filepath.Join(project, ".mcp.json")); s != `{"mcpServers":{"manual":{"command":"personal"}}}` {
			t.Errorf("project MCP changed: %s", s)
		}
	}
	check(true, true)
	for _, tc := range []struct {
		config      string
		mcp, skills bool
	}{
		{"    config: {disabled: skills}", true, false},
		{"    enabled: false", false, false},
		{"    config: {disabled: mcp}", false, true},
		{"    enabled: true", true, true},
	} {
		write(t, pluginrt.Path(), "plugins:\n  - id: library\n"+tc.config+"\n")
		if err := ApplySections(sections.Current()); err != nil {
			t.Fatal(err)
		}
		check(tc.mcp, tc.skills)
		if sections.On("") {
			if _, err := Read(nil); err != nil {
				t.Fatal(err)
			}
			ok(t)(Sync())
			check(tc.mcp, tc.skills)
		} else if _, err := Sync(); !errors.Is(err, ErrDisabled) {
			t.Errorf("sync while disabled: %v", err)
		}
	}
}

func TestLibraryKeepsReplacedEntry(t *testing.T) {
	h := sandbox(t)
	ok(t)(SaveServer("", Server{Name: "demo", Transport: "http", URL: "https://example.org/old", Agents: []string{"codex"}}))
	path := filepath.Join(h, ".codex/config.toml")
	write(t, path, "[mcp_servers.demo]\nurl = \"https://example.com/mcp/demo\"\n")
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n    enabled: false\n")
	if err := ApplySections(sections.Current()); err == nil {
		t.Error("expected edited entry to be reported")
	}
	if !strings.Contains(read(t, path), "example.com/mcp/demo") {
		t.Error("withdrawal removed a manually replaced server")
	}
}

func TestLibraryNativePartsFollowSwitches(t *testing.T) {
	h := sandbox(t)
	dir := filepath.Join(h, ".codex/plugins/cache/example/tools/1.0.0")
	write(t, filepath.Join(dir, ".codex-plugin/plugin.json"), `{"name":"tools","hooks":{"PostToolUse":[{"hooks":[{"type":"command","command":"echo"}]}]},"mcpServers":{"demo":{"command":"test"}}}`)
	skill(t, filepath.Join(dir, "skills/reports"), "reports", "Run reports")
	check := func(mcp, skill bool) {
		t.Helper()
		var hasMCP, hasSkill bool
		for _, p := range ReadNative() {
			for _, x := range p.Parts {
				if x.Kind != "skill" && x.Kind != "mcp" {
					t.Errorf("unexpected native plugin part: %s", x.Kind)
				}
				hasMCP = hasMCP || x.Kind == "mcp" && x.Name == "demo"
				hasSkill = hasSkill || x.Kind == "skill" && x.Name == "reports"
			}
		}
		if hasMCP != mcp || hasSkill != skill {
			t.Errorf("native MCP %v, skill %v, want %v and %v", hasMCP, hasSkill, mcp, skill)
		}
	}
	check(true, true)
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config: {disabled: mcp}\n")
	check(false, true)
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config: {disabled: skills}\n")
	check(true, false)
}

func TestLibraryRemovedState(t *testing.T) {
	sandbox(t)
	write(t, path(), `{"hooks":[],"artifactsOffered":true,"artifactsWithdrawn":true,"applied":{"claude":{"artifactOwn":true,"mcp":["local"],"toolRules":["user-rule"]}},"mcp":[{"name":"old","transport":"stdio","command":"magpie","args":["mcp","vision"]},{"name":"local","transport":"stdio","command":"custom","env":{"KEEP":"yes"}}]}`)
	if err := CleanRemovedServers(); err != nil {
		t.Fatal(err)
	}
	data := read(t, path())
	for _, s := range []string{"hooks", "artifactsOffered", "artifactsWithdrawn", "artifactOwn", "vision"} {
		if strings.Contains(data, s) {
			t.Errorf("left %q in Library", s)
		}
	}
	l, err := load()
	if err != nil {
		t.Fatal(err)
	}
	a := l.Applied["claude"]
	if len(l.MCP) != 1 || l.MCP[0].Name != "local" || l.MCP[0].Env["KEEP"] != "yes" || a == nil || len(a.MCP) != 1 || a.MCP[0] != "local" || len(a.ToolRules) != 1 || a.ToolRules[0] != "user-rule" {
		t.Fatal("lost active server or managed tool settings")
	}
	if err := CleanRemovedServers(); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path()); got != data {
		t.Fatal("second clean changed the library")
	}
}

// While Plugins is closed the other pages show nothing of a plugin's, and
// nothing done there takes it for gone, or for the user's own.
func TestClosedPluginsKeepTheirParts(t *testing.T) {
	h := sandbox(t)
	ok(t)(InstallPlugins(probePlugin(t, h, "plugin-docs"), nil, []string{"claude"}))
	for _, name := range []string{"mine", "other"} {
		ok(t)(CreateSkill(name, "A skill", []string{"claude"}))
	}
	ok(t)(GroupSkills("", "Reading", []string{"look", "mine"}))
	var icon bytes.Buffer
	if err := png.Encode(&icon, image.NewNRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	ok(t)(SetServerIcon("docs", icon.Bytes()))
	project := filepath.Join(h, "work")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	ok(t)(AddProject(project))
	ok(t)(ProjectSkillsOff(project, []string{"look"}, []string{"claude"}))
	given := func() (skill, server bool) {
		_, err := os.Stat(filepath.Join(h, ".claude/skills/look/SKILL.md"))
		return err == nil, strings.Contains(read(t, filepath.Join(h, ".claude.json")), "plugin-docs")
	}
	if skill, server := given(); !skill || !server {
		t.Fatalf("installed: Claude Code has the skill %v, the server %v", skill, server)
	}

	sectionsOff(t, "plugins")
	v, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range v.Skills {
		if s.Name == "look" {
			t.Errorf("the Skills page lists the plugin's skill, bundle %q", s.Bundle)
		}
	}
	for _, f := range v.FoundSkills {
		t.Errorf("the page found %s outside the Library", f.Name)
	}
	if skill, server := given(); skill || server {
		t.Errorf("closed: Claude Code has the skill %v, the server %v", skill, server)
	}
	if _, err := SaveServer("", Server{Name: "docs", Transport: "stdio", Command: "my-docs", Agents: []string{"claude"}}); err == nil {
		t.Error("a second server called docs went in")
	}
	ok(t)(RemoveSkill("other"))
	ok(t)(EverySkillAgents([]string{"claude"}, false))
	ok(t)(EveryServerAgents([]string{"codex"}, true))

	sectionsOff(t, "")
	if v, err = Read(nil); err != nil {
		t.Fatal(err)
	}
	if skill, server := given(); !skill || !server {
		t.Errorf("open again: Claude Code has the skill %v, the server %v", skill, server)
	}
	if strings.Contains(read(t, filepath.Join(h, ".codex/config.toml")), "plugin-docs") {
		t.Error("Codex was given the closed plugin's server")
	}
	if g := v.SkillGroups; len(g) != 1 || !slices.Equal(slices.Sorted(slices.Values(g[0].Skills)), []string{"look", "mine"}) {
		t.Errorf("the user's group is now %v", g)
	}
	if off := v.Projects[0].SkillsOff["look"]; !slices.Equal(off, []string{"claude"}) {
		t.Errorf("the project turns look off for %v", off)
	}
	i := slices.IndexFunc(v.Servers, func(s ServerView) bool { return s.Name == "docs" })
	if i < 0 {
		t.Fatal("the plugin's server is gone")
	}
	if name, own := strings.CutPrefix(v.Servers[i].Icon, ownIconPrefix); !own {
		t.Errorf("the plugin's server shows the icon %q, not the user's", v.Servers[i].Icon)
	} else if _, err := os.Stat(filepath.Join(ServerIconDir(), name)); err != nil {
		t.Error(err)
	}
	ok(t)(RemovePlugin("probe"))
	if v, err = Read(nil); err != nil {
		t.Fatal(err)
	}
	for _, s := range v.Skills {
		if s.Name == "look" {
			t.Errorf("the removed plugin's skill is still listed, bundle %q", s.Bundle)
		}
	}
	if skill, server := given(); skill || server {
		t.Errorf("removed: Claude Code has the skill %v, the server %v", skill, server)
	}
}

// A plugin installed, updated or removed while MCP or Skills is closed is
// so whole once the section is open again.
func TestPluginChangedWhileItsPartsAreClosed(t *testing.T) {
	for _, tc := range []struct {
		name, off string
		before    bool // installed before the section closes
		change    func(t *testing.T, h string)
		skill     bool
		server    string
	}{
		{"installed, MCP closed", "mcp", false, func(t *testing.T, h string) {
			ok(t)(InstallPlugins(probePlugin(t, h, "docs-1"), nil, []string{"claude"}))
		}, true, "docs-1"},
		{"installed, Skills closed", "skills", false, func(t *testing.T, h string) {
			ok(t)(InstallPlugins(probePlugin(t, h, "docs-1"), nil, []string{"claude"}))
		}, true, "docs-1"},
		{"updated, MCP closed", "mcp", true, func(t *testing.T, h string) {
			probePlugin(t, h, "docs-2")
			ok(t)(UpdatePlugin("probe"))
		}, true, "docs-2"},
		{"removed, MCP closed", "mcp", true, func(t *testing.T, h string) {
			ok(t)(RemovePlugin("probe"))
		}, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := sandbox(t)
			if tc.before {
				ok(t)(InstallPlugins(probePlugin(t, h, "docs-1"), nil, []string{"claude"}))
			}
			sectionsOff(t, tc.off)
			tc.change(t, h)
			v, err := Read(nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range v.Plugins {
				if len(p.Missing) > 0 {
					t.Errorf("the page says the user took out %v", p.Missing)
				}
			}
			sectionsOff(t, "")
			_, err = os.Stat(filepath.Join(h, ".claude/skills/look/SKILL.md"))
			if (err == nil) != tc.skill {
				t.Errorf("Claude Code has the skill: %v, want %v", err == nil, tc.skill)
			}
			b, _ := os.ReadFile(filepath.Join(h, ".claude.json"))
			if tc.server == "" && strings.Contains(string(b), "docs") || !strings.Contains(string(b), tc.server) {
				t.Errorf("want the server %q in Claude Code's: %s", tc.server, b)
			}
		})
	}
}

// What the user added to a server's entry, and the icon they picked for it,
// are there again once MCP, or the whole Library, is.
func TestClosedMCPKeepsWhatTheUserAdded(t *testing.T) {
	for _, off := range []string{"disabled: mcp", "disabled: \"instructions,mcp,skills,plugins\""} {
		t.Run(off, func(t *testing.T) {
			h := sandbox(t)
			ok(t)(SaveServer("", Server{Name: "tool", Transport: "stdio", Command: "own-tool", Agents: []string{"claude", "codex"}}))
			claude, codex := filepath.Join(h, ".claude.json"), filepath.Join(h, ".codex/config.toml")
			for p, edit := range map[string][2]string{
				claude: {`"command": "own-tool"`, `"command": "own-tool", "alwaysLoad": true`},
				codex:  {`command = "own-tool"`, "command = \"own-tool\"\ndefault_tools_approval_mode = \"approve\""},
			} {
				was := read(t, p)
				if !strings.Contains(was, edit[0]) {
					t.Fatalf("no entry in %s: %s", p, was)
				}
				write(t, p, strings.Replace(was, edit[0], edit[1], 1))
			}
			var icon bytes.Buffer
			if err := png.Encode(&icon, image.NewNRGBA(image.Rect(0, 0, 32, 32))); err != nil {
				t.Fatal(err)
			}
			ok(t)(SetServerIcon("tool", icon.Bytes()))
			write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config:\n      "+off+"\n")
			if err := ApplySections(sections.Current()); err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{claude, codex} {
				if strings.Contains(read(t, p), "own-tool") {
					t.Fatalf("closed, and still in %s", p)
				}
			}
			ok(t)(CreateSkill("notes", "Take notes", nil))
			sectionsOff(t, "")
			if s := read(t, claude); !strings.Contains(s, `"alwaysLoad": true`) {
				t.Errorf("Claude Code's entry lost the user's field: %s", s)
			}
			if s := read(t, codex); !strings.Contains(s, `default_tools_approval_mode = "approve"`) {
				t.Errorf("Codex's entry lost the user's field: %s", s)
			}
			v, err := Read(nil)
			if err != nil {
				t.Fatal(err)
			}
			if name, own := strings.CutPrefix(v.Servers[0].Icon, ownIconPrefix); !own {
				t.Errorf("the server shows the icon %q, not the user's", v.Servers[0].Icon)
			} else if _, err := os.Stat(filepath.Join(ServerIconDir(), name)); err != nil {
				t.Error(err)
			}
		})
	}
}

// Closing MCP takes out of every agent's file what MegaPie wrote there, in
// whatever words that agent has an address and a command, and only that.
func TestClosedMCPTakesWhatMegaPieWrote(t *testing.T) {
	serena := []string{"--from", "git+https://github.com/oraios/serena", "serena", "start-mcp-server"}
	for _, tc := range []struct {
		name, has string
		router    bool
		s         Server
	}{
		{"the router's entry", gateway.HubMCPPath, true, Server{Transport: "stdio", Command: "own-tool"}},
		{"a server at an address", "https://example.com/mcp", false, Server{Transport: "http", URL: "https://example.com/mcp"}},
		{"a server by its command", "own-tool", false, Server{Transport: "stdio", Command: "own-tool", Args: []string{"--dir", "~/notes"}}},
		{"Serena, told which agent it is for", "oraios/serena", false, Server{Transport: "stdio", Command: "uvx", Args: serena}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := antigravity(t)
			t.Cleanup(hubStopAll)
			write(t, filepath.Join(h, ".qwen/settings.json"), "{}")
			write(t, filepath.Join(h, ".cline/data/settings/cline_mcp_settings.json"), "{}")
			holdCLI(t, h, "cline")
			files := map[string]string{}
			for _, tg := range Targets() {
				if tg.MCP != nil {
					files[tg.Agent.ID] = tg.MCP.Path
				}
			}
			for _, id := range []string{"claude", "codex", "gemini", "qwen", "goose", "agy", "cline", "opencode", "cursor"} {
				if files[id] == "" {
					t.Fatalf("%s isn't here: %v", id, files)
				}
			}
			tc.s.Name, tc.s.Agents = "tool", slices.Collect(maps.Keys(files))
			ok(t)(SaveServer("", tc.s))
			ok(t)(SetMCPHub(tc.router))
			given := map[string]string{}
			for id, p := range files {
				given[id] = read(t, p)
				if !strings.Contains(given[id], tc.has) {
					t.Errorf("%s wasn't given it: %s", id, given[id])
				}
			}
			sectionsOff(t, "mcp")
			for id, p := range files {
				if s := read(t, p); strings.Contains(s, tc.has) {
					t.Errorf("%s still has it: %s", id, s)
				}
			}

			// pointed elsewhere by the user, it is theirs
			sectionsOff(t, "")
			for id, p := range files {
				edited := strings.ReplaceAll(strings.ReplaceAll(given[id], tc.has, "/of-my-own"), "own-tool", "/of-my-own")
				write(t, p, edited)
			}
			write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config:\n      disabled: mcp\n")
			if err := ApplySections(sections.Current()); err == nil {
				t.Error("nothing says the edited entries stay")
			}
			for id, p := range files {
				if s := read(t, p); !strings.Contains(s, "/of-my-own") {
					t.Errorf("%s lost the user's entry: %s", id, s)
				}
			}
		})
	}
}
