package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOmpProjectSkillsUseItsNativeFolder(t *testing.T) {
	h, proj := projectLib(t)
	custom := filepath.Join(h, "custom-omp")
	t.Setenv("PI_CONFIG_DIR", custom)
	user := filepath.Join(custom, "agent", "config.yml")
	write(t, user, "skills:\n  enableAgentsProject: false\n")
	if got := ProjectSkillsDir("omp"); got != ".omp/skills" {
		t.Fatalf("omp's native project skills folder: %q", got)
	}
	write(t, filepath.Join(proj, ".omp", "skills", "mine", "SKILL.md"), "my own skill\n")
	ok(t)(ProjectSkill(proj, "pdf", []string{"omp", "codex"}))
	for _, rel := range []string{".omp/skills/pdf", ".agents/skills/pdf"} {
		p := filepath.Join(proj, rel)
		if !isLink(t, p) || !ours(p, "pdf") {
			t.Errorf("%s isn't linked to the library skill", rel)
		}
		if _, err := os.Stat(filepath.Join(p, "SKILL.md")); err != nil {
			t.Error(err)
		}
	}
	if ex := excluded(t, proj); !strings.Contains(ex, "/.omp/skills/pdf\n") || strings.Contains(ex, "/.omp/skills/mine\n") {
		t.Errorf("project exclusion: %s", ex)
	}
	ok(t)(ProjectSkill(proj, "pdf", []string{"codex"}))
	gone(t, filepath.Join(proj, ".omp", "skills", "pdf"))
	if got := read(t, filepath.Join(proj, ".omp", "skills", "mine", "SKILL.md")); got != "my own skill\n" {
		t.Errorf("the user's native skill changed: %q", got)
	}
	there(t, filepath.Join(proj, ".agents", "skills", "pdf"))
	if got := read(t, user); got != "skills:\n  enableAgentsProject: false\n" {
		t.Errorf("custom user settings changed: %q", got)
	}
	gone(t, filepath.Join(custom, "agent", "skills", "pdf"))
}

func TestOmpProjectPluginHasSkillsWithoutMCP(t *testing.T) {
	_, proj, other := pluginProjects(t)
	r := ok(t)(ProjectPlugin(proj, "acme-kit", []string{"omp"}))
	if len(r.Problems) != 0 {
		t.Fatalf("omp project plugin: %+v", r.Problems)
	}
	there(t, filepath.Join(proj, ".omp", "skills", "tdd", "SKILL.md"))
	gone(t, filepath.Join(proj, ".omp/mcp.json"))
	gone(t, filepath.Join(other, ".omp"))
	ok(t)(ProjectPlugin(proj, "acme-kit", nil))
	gone(t, filepath.Join(proj, ".omp"))
}
