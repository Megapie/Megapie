package library

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/library/sections"
	"github.com/yetone/magpie/internal/pluginrt"
)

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
