package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func anyStrs(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func scopeProject(t *testing.T) (h, proj string) {
	h = hubSandbox(t)
	proj = filepath.Join(t.TempDir(), "shop")
	write(t, filepath.Join(proj, ".gitignore"), "node_modules/\n")
	gitInit(t, proj)
	ok(t)(AddProject(proj))
	return h, proj
}

// A global skill turned off in one project for Claude Code (novel ≠
// coding search) goes in the project's .claude/settings.local.json, which
// Claude Code keeps out of git; a value the user set there stays theirs.
func TestProjectSkillOff(t *testing.T) {
	_, proj := projectLib(t)
	ok(t)(SkillAgents("pdf", []string{"claude", "codex"}))
	ok(t)(SkillAgents("docx", []string{"claude"}))
	if _, err := ProjectSkillsOff(proj, []string{"pdf"}, []string{"codex"}); err == nil {
		t.Error("codex was taken")
	}
	ok(t)(ProjectSkillsOff(proj, []string{"pdf", "docx"}, []string{"claude"}))
	f := filepath.Join(proj, ".claude", "settings.local.json")
	if got := servers(t, f, "skillOverrides"); got["pdf"] != "off" || got["docx"] != "off" {
		t.Errorf("skillOverrides: %v", got)
	}
	if g := excluded(t, proj); !strings.Contains(g, "/.claude/settings.local.json\n") {
		t.Errorf("info/exclude:\n%s", g)
	}
	// the user's own value for docx is theirs from then on
	write(t, f, `{"skillOverrides": {"pdf": "off", "docx": "user-invocable-only"}, "theirs": 1}`)
	ok(t)(ProjectSkillsOff(proj, []string{"pdf", "docx"}, nil))
	if got := servers(t, f, "skillOverrides"); got["pdf"] != nil || got["docx"] != "user-invocable-only" {
		t.Errorf("skillOverrides after: %v", got)
	}

	// a file magpie made, with nothing else in it, goes
	os.Remove(f)
	ok(t)(ProjectSkillsOff(proj, []string{"pdf"}, []string{"claude"}))
	ok(t)(ProjectSkillsOff(proj, []string{"pdf"}, nil))
	gone(t, f)
}

func TestProjectSkillOffFollowsGlobal(t *testing.T) {
	for _, how := range []string{"single", "group", "all", "removed", "saved"} {
		t.Run(how, func(t *testing.T) {
			_, dir := projectLib(t)
			ok(t)(SkillAgents("pdf", []string{"claude", "codex"}))
			ok(t)(SkillAgents("docx", []string{"claude"}))
			ok(t)(ProjectSkillsOff(dir, []string{"pdf", "docx"}, []string{"claude"}))
			file := filepath.Join(dir, ".claude", "settings.local.json")
			if got := servers(t, file, "skillOverrides"); got["pdf"] != "off" || got["docx"] != "off" {
				t.Fatalf("initial overrides: %v", got)
			}
			write(t, file, `{"skillOverrides":{"pdf":"off","docx":"off","mine":"off"},"other":true}`)
			switch how {
			case "single":
				ok(t)(SkillAgents("pdf", []string{"codex"}))
			case "group":
				ok(t)(SomeSkillsAgents([]string{"pdf"}, []string{"claude"}, false))
			case "all":
				ok(t)(EverySkillAgents([]string{"claude"}, false))
			case "removed":
				ok(t)(RemoveSkill("pdf"))
			case "saved":
				// A library written before exclusions followed the global switch.
				l := loaded(t)
				l.skill("pdf").Agents = nil
				if err := l.save(); err != nil {
					t.Fatal(err)
				}
				ok(t)(Sync())
			}
			l, err := readSaved()
			if err != nil {
				t.Fatal(err)
			}
			off := l.project(dir).SkillsOff
			if _, kept := off["pdf"]; kept || slices.Contains(off["docx"], "claude") != (how != "all") {
				t.Errorf("saved exclusions: %v", off)
			}
			got := servers(t, file, "skillOverrides")
			if got["pdf"] != nil || (got["docx"] == "off") != (how != "all") || got["mine"] != "off" {
				t.Errorf("project overrides: %v", got)
			}
			if how != "removed" {
				ok(t)(SkillAgents("pdf", []string{"claude"}))
				if got := servers(t, file, "skillOverrides"); got["pdf"] != nil {
					t.Errorf("re-enabling Claude restored its old exclusion: %v", got)
				}
			}
		})
	}
}

// A new git worktree follows the main project's set (WhyULose0 on X):
// the same skills in the project's folder in it, kept out of
// git by the repository's one info/exclude; a worktree removed is let go.
func TestProjectWorktreeFollows(t *testing.T) {
	_, proj := scopeProject(t)
	src := filepath.Join(t.TempDir(), "src")
	skill(t, filepath.Join(src, "pdf"), "pdf", "Read PDFs")
	ok(t)(InstallSkills(src, []string{"pdf"}, nil))
	ok(t)(ProjectSkill(proj, "pdf", []string{"claude"}))

	// git worktree add ../shop-wt
	wt := filepath.Join(filepath.Dir(proj), "shop-wt")
	own := filepath.Join(proj, ".git", "worktrees", "shop-wt")
	write(t, filepath.Join(wt, ".git"), "gitdir: "+own+"\n")
	write(t, filepath.Join(own, "gitdir"), filepath.Join(wt, ".git")+"\n")
	write(t, filepath.Join(own, "commondir"), "../..\n")
	l, _ := load()
	if !l.treesChanged() {
		t.Fatal("a new worktree isn't noticed")
	}
	keepProjectTrees()
	if p := filepath.Join(wt, ".claude", "skills", "pdf"); !isLink(t, p) {
		t.Errorf("the worktree hasn't the project's skill")
	}
	if g := excluded(t, proj); strings.Count(g, "/.claude/skills/pdf\n") != 1 {
		t.Errorf("info/exclude:\n%s", g)
	}
	v, _ := Read(nil)
	if !slices.Equal(v.Projects[0].Trees, []string{wt}) {
		t.Errorf("trees: %v", v.Projects[0].Trees)
	}
	if l, _ = load(); l.treesChanged() {
		t.Error("synced again with nothing changed")
	}

	// a change to the project reaches the worktree
	ok(t)(ProjectSkill(proj, "pdf", nil))
	gone(t, filepath.Join(wt, ".claude", "skills", "pdf"))

	// git worktree remove: magpie lets it go
	os.RemoveAll(wt)
	os.RemoveAll(own)
	if l, _ = load(); !l.treesChanged() {
		t.Fatal("a worktree removed isn't noticed")
	}
	keepProjectTrees()
	if v, _ := Read(nil); len(v.Projects[0].Trees) != 0 {
		t.Errorf("trees after: %v", v.Projects[0].Trees)
	}
}

// #7252 (jinpwng): a project kept to its own checkout gives the
// repository's other worktrees nothing of its set, its plugins for Pi
// included, and what magpie put there before comes out; off, they
// follow it again.
func TestProjectMainOnly(t *testing.T) {
	_, proj := scopeProject(t)
	src := filepath.Join(t.TempDir(), "src")
	skill(t, filepath.Join(src, "pdf"), "pdf", "Read PDFs")
	ok(t)(InstallSkills(src, []string{"pdf"}, nil))
	ok(t)(ProjectSkill(proj, "pdf", []string{"claude"}))
	forPi := func(name string) {
		t.Helper()
		src := filepath.Join(t.TempDir(), name)
		write(t, filepath.Join(src, "package.json"), `{"name":"`+name+`","pi":{"extensions":["./index.ts"]}}`)
		write(t, filepath.Join(src, "index.ts"), "export default function () {}\n")
		ok(t)(InstallPlugins(src, nil, []string{}))
		ok(t)(ProjectPlugin(proj, name, []string{"pi"}))
	}
	forPi("pi-demo")

	// git worktree add ../shop-wt
	wt := filepath.Join(filepath.Dir(proj), "shop-wt")
	own := filepath.Join(proj, ".git", "worktrees", "shop-wt")
	write(t, filepath.Join(wt, ".git"), "gitdir: "+own+"\n")
	write(t, filepath.Join(own, "gitdir"), filepath.Join(wt, ".git")+"\n")
	write(t, filepath.Join(own, "commondir"), "../..\n")
	keepProjectTrees()
	wtPi := filepath.Join(wt, ".pi", "settings.json")
	if !strings.Contains(read(t, wtPi), "pi-demo") {
		t.Fatal("the worktree hasn't the project's plugin for Pi")
	}

	ok(t)(ProjectMainOnly(proj, true))
	gone(t, filepath.Join(wt, ".claude", "skills", "pdf"))
	gone(t, wtPi)
	// the project itself keeps all of it
	if !isLink(t, filepath.Join(proj, ".claude", "skills", "pdf")) || !strings.Contains(read(t, filepath.Join(proj, ".pi", "settings.json")), "pi-demo") {
		t.Error("the project lost its own set")
	}
	v, _ := Read(nil)
	if !v.Projects[0].MainOnly || len(v.Projects[0].Trees) != 0 {
		t.Errorf("view: mainOnly %v, trees %v", v.Projects[0].MainOnly, v.Projects[0].Trees)
	}
	if l, _ := load(); l.treesChanged() {
		t.Error("a project kept to its checkout is synced again and again")
	}
	// a change to the project, and a worktree made since, stay out
	forPi("pi-other")
	wt2 := filepath.Join(filepath.Dir(proj), "shop-wt2")
	own2 := filepath.Join(proj, ".git", "worktrees", "shop-wt2")
	write(t, filepath.Join(wt2, ".git"), "gitdir: "+own2+"\n")
	write(t, filepath.Join(own2, "gitdir"), filepath.Join(wt2, ".git")+"\n")
	write(t, filepath.Join(own2, "commondir"), "../..\n")
	keepProjectTrees()
	gone(t, wtPi)
	gone(t, filepath.Join(wt2, ".pi", "settings.json"))

	// off: they follow it again
	ok(t)(ProjectMainOnly(proj, false))
	for _, d := range []string{wt, wt2} {
		if s := read(t, filepath.Join(d, ".pi", "settings.json")); !strings.Contains(s, "pi-demo") || !strings.Contains(s, "pi-other") {
			t.Errorf("%s doesn't follow again:\n%s", d, s)
		}
	}
}
