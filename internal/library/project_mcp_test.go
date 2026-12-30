package library

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/tidwall/jsonc"
)

// mcpProject is a sandbox with two library servers on no agent and a
// project folder with a .gitignore and a .mcp.json of the user's.
func mcpProject(t *testing.T) (h, proj string) {
	h = sandbox(t)
	ok(t)(SaveServer("", Server{Name: "fs", Transport: "stdio", Command: "npx", Args: []string{"-y", "fs"}}))
	ok(t)(SaveServer("", Server{Name: "docs", Transport: "http", URL: "https://docs.example/mcp"}))
	proj = filepath.Join(t.TempDir(), "app")
	write(t, filepath.Join(proj, ".gitignore"), "node_modules/\n")
	gitInit(t, proj)
	write(t, filepath.Join(proj, ".mcp.json"), `{
  // the team's own
  "mcpServers": {"team": {"command": "team-mcp"}},
  "other": 1
}
`)
	ok(t)(AddProject(proj))
	return h, proj
}

func jsonOf(t *testing.T, p string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(jsonc.ToJSON([]byte(read(t, p))), &m); err != nil {
		t.Fatalf("%s: %v\n%s", p, err, read(t, p))
	}
	return m
}

func servers(t *testing.T, p, key string) map[string]any {
	t.Helper()
	m, _ := jsonOf(t, p)[key].(map[string]any)
	return m
}

func TestRemoveProjectKeep(t *testing.T) {
	h, proj := mcpProject(t)
	src := filepath.Join(h, "src")
	skill(t, filepath.Join(src, "pdf"), "pdf", "Read PDFs")
	ok(t)(InstallSkills(src, []string{"pdf"}, nil))
	ok(t)(ProjectSkill(proj, "pdf", []string{"claude", "codex"}))
	write(t, filepath.Join(proj, ".pi/mcp.json"), "{}")
	files := map[string]string{}
	for _, f := range []string{".mcp.json", ".pi/mcp.json", ".gitignore"} {
		files[f] = read(t, filepath.Join(proj, f))
	}

	ok(t)(RemoveProject(proj, true))
	if v, _ := Read(nil); len(v.Projects) != 0 {
		t.Errorf("projects: %+v", v.Projects)
	}
	check := func(when string) {
		t.Helper()
		for f, was := range files {
			if got := read(t, filepath.Join(proj, f)); got != was {
				t.Errorf("%s: %s changed:\n%s\nwas:\n%s", when, f, got, was)
			}
		}
		for _, e := range []string{".claude/skills/pdf", ".agents/skills/pdf"} {
			if _, err := os.Stat(filepath.Join(proj, e, "SKILL.md")); err != nil {
				t.Errorf("%s: %s: %v", when, e, err)
			}
		}
	}
	check("removed")
	// nothing magpie does later takes them out
	ok(t)(Sync())
	ok(t)(RemoveServer("fs"))
	check("later")
}

func TestProjectLeavesMCPFilesAlone(t *testing.T) {
	sandbox(t)
	dir := t.TempDir()
	const data = `{"mcpServers":{"docs":{"command":"own"}}}`
	file := filepath.Join(dir, ".mcp.json")
	write(t, file, data)
	ok(t)(SaveServer("", Server{Name: "docs", Transport: "stdio", Command: "other", Agents: []string{"claude", "codex"}}))
	check := func() {
		t.Helper()
		if got := read(t, file); got != data {
			t.Fatalf("project file changed: %s", got)
		}
		gone(t, filepath.Join(dir, ".codex/config.toml"))
	}
	ok(t)(AddProject(dir))
	check()
	ok(t)(Sync())
	check()
	ok(t)(RemoveProject(dir, false))
	check()
}
