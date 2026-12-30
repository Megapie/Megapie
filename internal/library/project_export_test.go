package library

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectExportApply(t *testing.T) {
	_, a, _ := pluginProjects(t)
	ok(t)(ProjectPlugin(a, "acme-kit", []string{"claude"}))

	e, err := ExportProject(a)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, own := range []string{"placed", "hooks", "subagents", "hookRecs", "agentFiles", "piRecs", "made", "wrote"} {
		if strings.Contains(string(b), `"`+own+`"`) {
			t.Errorf("the export carries %s: %s", own, b)
		}
	}

	// another computer: a library of its own, a folder of its own with
	// the user's hook in it, and none of the first folder
	h := sandbox(t)
	pluginAgents(t, h)
	var back ProjectExport
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	c := filepath.Join(t.TempDir(), "c")
	gitInit(t, c)
	f := filepath.Join(c, ".claude/settings.local.json")
	write(t, f, `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "echo mine"}]}]}}`)
	if err := os.RemoveAll(a); err != nil {
		t.Fatal(err)
	}

	out, err := ApplyProject(c, &back)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Saved) != 0 {
		t.Errorf("saved %q", out.Saved)
	}
	if len(out.Missing) != 1 || !strings.HasPrefix(out.Missing[0], "plugin acme-kit") {
		t.Errorf("missing %q", out.Missing)
	}
	for _, r := range out.Res {
		if len(r.Problems) > 0 {
			t.Errorf("problems: %+v", r.Problems)
		}
	}
	l := loadT(t)
	if p := l.project(c); p == nil {
		t.Fatalf("project: %+v", p)
	}
	got := read(t, f)
	if strings.Contains(got, "say bark") || !strings.Contains(got, "echo mine") {
		t.Errorf("settings.local.json:\n%s", got)
	}
	gone(t, filepath.Join(c, ".claude/agents/checker.md"))

	// again: nothing more
	out, err = ApplyProject(c, &back)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Saved) != 0 || len(out.Missing) != 1 {
		t.Errorf("again: saved %q, missing %q", out.Saved, out.Missing)
	}
	if n := strings.Count(read(t, f), "say bark"); n != 0 || !strings.Contains(read(t, f), "echo mine") {
		t.Errorf("again, %d entries:\n%s", n, read(t, f))
	}
	if _, err := ApplyProject(c, &ProjectExport{Kind: "other"}); err == nil {
		t.Error("a file that isn't an export was applied")
	}
}
