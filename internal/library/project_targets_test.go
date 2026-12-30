package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// eirc on Discord: Qoder and other agents could be given skills and MCP
// servers only user-wide. Each now gets a project's in the folder or file
// it reads them from there.
func TestProjectSkillsMoreAgents(t *testing.T) {
	_, proj := projectLib(t)
	ok(t)(ProjectSkill(proj, "pdf", []string{"qoder", "qoder-cn", "codebuddy", "commandcode", "droid", "cline"}))
	for _, e := range []string{".qoder/skills/pdf", ".codebuddy/skills/pdf", ".commandcode/skills/pdf", ".agents/skills/pdf"} {
		p := filepath.Join(proj, e)
		if !isLink(t, p) || !ours(p, "pdf") {
			t.Errorf("%s isn't a link to the library's", e)
		}
		if _, err := os.Stat(filepath.Join(p, "SKILL.md")); err != nil {
			t.Errorf("%s: %v", e, err)
		}
	}
	g := excluded(t, proj)
	for _, e := range []string{"/.qoder/skills/pdf", "/.codebuddy/skills/pdf", "/.commandcode/skills/pdf", "/.agents/skills/pdf"} {
		if !strings.Contains(g, e+"\n") {
			t.Errorf("info/exclude lacks %s:\n%s", e, g)
		}
	}
	// Qoder CN shares Qoder's project folder: one of the two taken away
	// leaves it for the other
	ok(t)(ProjectSkill(proj, "pdf", []string{"qoder-cn"}))
	if !isLink(t, filepath.Join(proj, ".qoder/skills/pdf")) {
		t.Error(".qoder/skills/pdf went while Qoder CN still has it")
	}
	gone(t, filepath.Join(proj, ".codebuddy"))
	ok(t)(RemoveProject(proj, false))
	gone(t, filepath.Join(proj, ".qoder"))
	if g := excluded(t, proj); g != "" {
		t.Errorf("info/exclude after: %q", g)
	}
}

func TestProjectQwen(t *testing.T) {
	h, proj := mcpProject(t)
	src := filepath.Join(h, "src")
	skill(t, filepath.Join(src, "pdf"), "pdf", "Read PDFs")
	ok(t)(InstallSkills(src, []string{"pdf"}, nil))
	qs := filepath.Join(proj, ".qwen", "settings.json")
	write(t, qs, `{
  // the team's
  "tools": {"exclude": ["run_shell_command"]},
  "mcpServers": {"linear": {"httpUrl": "https://mcp.linear.app/mcp"}}
}
`)
	if !strings.Contains(read(t, qs), "// the team's") || !strings.Contains(read(t, qs), "run_shell_command") {
		t.Errorf("the user's settings lost:\n%s", read(t, qs))
	}
	if _, err := os.Stat(filepath.Join(h, ".qwen", "settings.json")); err == nil {
		t.Error("Qwen Code's user-wide settings were written")
	}
	ok(t)(ProjectSkill(proj, "pdf", []string{"qwen"}))
	if p := filepath.Join(proj, ".qwen/skills/pdf"); !isLink(t, p) || !ours(p, "pdf") {
		t.Error(".qwen/skills/pdf isn't a link to the library's")
	}

	ok(t)(RemoveProject(proj, false))
	if s := servers(t, qs, "mcpServers"); len(s) != 1 || s["linear"] == nil {
		t.Errorf("after: %s", read(t, qs))
	}
	if _, err := os.Lstat(filepath.Join(proj, ".qwen/skills/pdf")); err == nil {
		t.Error(".qwen/skills/pdf left")
	}
	if ProjectMCPFile("qwen") != ".qwen/settings.json" || ProjectSkillsDir("qwen") != ".qwen/skills" {
		t.Error("ProjectMCPFile, ProjectSkillsDir")
	}
}

// xingchen_c on Discord: DeepSeek Harness couldn't be given a project's
// skills. It reads <projectRoot>/.agents/skills (and .dsh/skills), the
// project root being the nearest folder with a .git, so the project's
// shared folder is where it gets them, listed for it on the page too.
func TestProjectSkillsDsh(t *testing.T) {
	h, proj := projectLib(t)
	write(t, filepath.Join(h, ".dsh/profiles/web/cordis.patch.yml"), "[]\n")
	os.MkdirAll(filepath.Join(proj, ".git"), 0o755)
	ok(t)(ProjectSkill(proj, "pdf", []string{"dsh"}))
	p := filepath.Join(proj, ".agents/skills/pdf")
	if !isLink(t, p) || !ours(p, "pdf") {
		t.Errorf("%s isn't a link to the library's", p)
	}
	if g := excluded(t, proj); !strings.Contains(g, "/.agents/skills/pdf\n") {
		t.Errorf("info/exclude lacks /.agents/skills/pdf:\n%s", g)
	}
	v, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(v.Agents, func(a AgentView) bool { return a.ID == "dsh" })
	if i < 0 {
		t.Fatal("no dsh on the page")
	}
	if v.Agents[i].ProjectSkills != ".agents/skills" {
		t.Errorf("dsh's project skills: %q", v.Agents[i].ProjectSkills)
	}
	// it reads no project MCP file: its servers are rows in its profiles'
	// patch lists, which have no project layer
	if v.Agents[i].ProjectMCP != "" {
		t.Errorf("dsh's project MCP: %q", v.Agents[i].ProjectMCP)
	}
}
