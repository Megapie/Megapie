package library

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/yetone/magpie/internal/edit"
)

var projectSkillOffAgents = []string{"claude"}

func ProjectSkillOffAgents() []string { return slices.Clone(projectSkillOffAgents) }

// jsonKey is a key as one part of a gjson path; ok is false for one that
// a path can't name plainly.
func jsonKey(k string) (string, bool) {
	if strings.ContainsAny(k, `*?|#@\"`) {
		return "", false
	}
	return strings.ReplaceAll(k, ".", `\.`), true
}

func offFor(m map[string][]string, agent string) []string {
	var out []string
	for name, ids := range m {
		if slices.Contains(ids, agent) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// projectByKey is the project the router knows by key.
func (l *Library) projectByKey(key string) *Project {
	for _, p := range l.Projects {
		if projectKey(p.Dir) == key {
			return p
		}
	}
	return nil
}

// claudeSettingsRel is the file in a project Claude Code reads the user's
// own settings for it from, which it keeps out of git itself.
const claudeSettingsRel = ".claude/settings.local.json"

// pruneSkillsOff lets a project's off go once the skill isn't on for that
// agent in the library any more (turned off, or the skill removed): left,
// it hung on as an empty row and came back when the agent was given the
// skill again (Morganwan90, #8592). Overrides stays as it is, for
// syncSkillsOff to take magpie's own skillOverrides entries out of the file.
func (l *Library) pruneSkillsOff(p *Project) {
	for name, ids := range p.SkillsOff {
		s := l.skill(name)
		ids = slices.DeleteFunc(ids, func(id string) bool { return s == nil || !slices.Contains(s.Agents, id) })
		if len(ids) == 0 {
			delete(p.SkillsOff, name)
		} else {
			p.SkillsOff[name] = ids
		}
	}
}

// syncSkillsOff keeps skillOverrides.<skill> = "off" in the project's
// .claude/settings.local.json for each skill the project turns off for
// Claude Code; one the user set there themselves stays theirs.
func (l *Library) syncSkillsOff(p *Project, fail func(what string, err error)) {
	want := offFor(p.SkillsOff, "claude")
	if len(want) == 0 && len(p.Overrides) == 0 {
		return
	}
	abs := filepath.Join(p.Dir, filepath.FromSlash(claudeSettingsRel))
	if err := p.inside(abs); err != nil {
		fail("skills", err)
		return
	}
	var mine []string
	for _, name := range p.Overrides {
		if slices.Contains(want, name) {
			continue
		}
		k, _ := jsonKey(name)
		if v, ok := edit.GetJSON(abs, "skillOverrides."+k); ok && v != "off" {
			continue // the user's own by now
		}
		if err := edit.DelJSON(abs, "skillOverrides."+k); err != nil {
			fail(name, err)
			mine = append(mine, name)
		}
	}
	for _, name := range want {
		k, _ := jsonKey(name)
		if v, ok := edit.GetJSON(abs, "skillOverrides."+k); ok && !slices.Contains(p.Overrides, name) {
			if v != "off" {
				fail(name, fmt.Errorf("%s sets %s for this project already: it's left as it is", claudeSettingsRel, name))
			}
			continue
		}
		if !exists(abs) {
			if err := p.mkdirs(filepath.Dir(abs)); err != nil {
				fail(name, err)
				continue
			}
			if !slices.Contains(p.MadeFiles, claudeSettingsRel) {
				p.MadeFiles = append(p.MadeFiles, claudeSettingsRel)
			}
		}
		if err := edit.SetJSON(abs, edit.KV{Path: "skillOverrides." + k, Value: "off"}); err != nil {
			fail(name, err)
			continue
		}
		mine = append(mine, name)
	}
	sort.Strings(mine)
	p.Overrides = mine
}

// dropMadeFiles takes away each file magpie made once nothing is left in it;
// one with anything of the user's in it is theirs from then on.
func (p *Project) dropMadeFiles(fail func(what string, err error)) {
	p.MadeFiles = slices.DeleteFunc(p.MadeFiles, func(rel string) bool {
		if p.wroteIn(rel) {
			return false
		}
		abs := filepath.Join(p.Dir, filepath.FromSlash(rel))
		err := p.inside(abs)
		format := fmtClaude
		if strings.HasSuffix(rel, ".toml") {
			format = fmtCodex
		}
		if err == nil && blankFile(abs, format) {
			err = os.Remove(abs)
		}
		if err != nil && !os.IsNotExist(err) {
			fail(rel, err)
			return false
		}
		return true
	})
}

// wroteIn says whether something magpie wrote is in the project's file rel.
func (p *Project) wroteIn(rel string) bool {
	switch rel {
	case claudeSettingsRel:
		return len(p.Overrides)+len(p.ClaudeWrote) > 0
	case piSettingsRel:
		return len(p.PiRecs) > 0
	case codexProjectRel:
		return len(p.Wrote[rel])+len(p.CodexOff) > 0
	}
	return len(p.Wrote[rel]) > 0
}

// ---- worktrees -------------------------------------------------------------

// syncTrees gives the project's folder in each other worktree of its
// repository the project's set, as its own project magpie keeps records
// of (Project.Trees), and takes it back out of a folder that is no longer
// one of them. A worktree gone from disk takes its records with it:
func (l *Library) syncTrees(p *Project, b *backups, res *Result) {
	var dirs []string
	if !p.MainOnly {
		dirs = p.treeDirs()
	}
	active := make([]*Project, len(dirs))
	for i, d := range dirs {
		t := p.tree(d)
		if t == nil {
			t = &Project{Dir: d}
		}
		t.Copy, t.Skills, t.SkillsOff = p.Copy, p.Skills, p.SkillsOff
		t.Instr, t.InstrAgents, t.Plugins, t.ClaudePlugins = p.Instr, p.InstrAgents, p.Plugins, p.ClaudePlugins
		t.Servers, t.ServersOff = p.Servers, p.ServersOff
		active[i] = t
	}
	activeRes := make([]Result, len(active))
	runWithPool(len(active), l.syncSem, func(i int) {
		l.syncFolder(active[i], b, &activeRes[i])
	})
	var trees []*Project
	for i, t := range active {
		res.Problems = append(res.Problems, activeRes[i].Problems...)
		trees = append(trees, t)
	}
	var stale []*Project
	seenStale := map[string]bool{}
	for _, t := range p.Trees {
		if seenStale[t.Dir] || slices.ContainsFunc(trees, func(x *Project) bool { return x.Dir == t.Dir }) {
			continue
		}
		seenStale[t.Dir] = true
		if fi, err := os.Stat(t.Dir); err != nil || !fi.IsDir() {
			continue
		}
		// no longer one of the repository's worktrees, or no longer the
		// project's: what magpie put there comes out
		t.Skills, t.SkillsOff = nil, nil
		t.Instr, t.InstrAgents, t.Plugins, t.ClaudePlugins = "", nil, nil, nil
		t.Servers, t.ServersOff = nil, nil
		stale = append(stale, t)
	}
	staleRes := make([]Result, len(stale))
	runWithPool(len(stale), l.syncSem, func(i int) {
		l.syncFolder(stale[i], b, &staleRes[i])
	})
	for i, t := range stale {
		res.Problems = append(res.Problems, staleRes[i].Problems...)
		if t.holds() {
			trees = append(trees, t)
		}
	}
	for _, t := range trees {
		t.Trees = nil
	}
	p.Trees = trees
}

func (p *Project) tree(dir string) *Project {
	for _, t := range p.Trees {
		if t.Dir == dir {
			return t
		}
	}
	return nil
}

// holds says whether magpie has anything of its own in the project still, in
// its folder in another worktree too.
func (p *Project) holds() bool {
	return len(p.Placed) > 0 || len(p.Overrides) > 0 || len(p.MadeFiles) > 0 || len(p.InstrFiles) > 0 || len(p.ClaudeWrote) > 0 || len(p.PiRecs) > 0 ||
		len(p.Wrote) > 0 || len(p.CodexOff) > 0 || p.Claude != nil || slices.ContainsFunc(p.Trees, (*Project).holds)
}

// ignored are the files and folders of the project magpie put there, which
// are kept out of git.
func (p *Project) ignored() []string {
	out := slices.Concat(p.Placed, p.MadeFiles)
	// a file magpie made for the project's instructions; one of the
	// user's, in git or not, stays as git has it
	for _, f := range p.InstrFiles {
		if f.Made {
			out = append(out, f.Path)
		}
	}
	return out
}

// treesChanged says whether a project's repository has a worktree its
// records don't, or lost one: the library is synced again then
// (keepProjectTrees), for a worktree made with git to follow its project.
func (l *Library) treesChanged() bool {
	for _, p := range l.Projects {
		// a folder made a repository since (git init): its entries go
		// into the new info/exclude
		if len(p.ignored()) > 0 {
			if g, ok := gitOf(p.Dir); ok {
				b, _ := os.ReadFile(filepath.Join(g.Common, "info", "exclude"))
				if !strings.Contains(string(b), excludeBegin(p.Dir)) {
					return true
				}
			}
		}
		// kept to its own checkout: no worktree follows it, and the
		// change that kept it so took them out
		if p.MainOnly {
			continue
		}
		if len(p.Skills)+len(p.SkillsOff)+len(p.InstrAgents)+len(p.Plugins)+len(p.ClaudePlugins) == 0 && len(p.Trees) == 0 {
			continue
		}
		dirs := p.treeDirs()
		if len(dirs) != len(p.Trees) {
			return true
		}
		for _, d := range dirs {
			if p.tree(d) == nil {
				return true
			}
		}
	}
	return false
}

// keepProjectTrees syncs the library again when a project's repository
// has a new worktree, or lost one, or the project's folder became a
// repository.
func keepProjectTrees() {
	mu.Lock()
	l, err := load()
	mu.Unlock()
	if err != nil || !l.treesChanged() {
		return
	}
	if _, err := change(func(l *Library) error { l.bg = true; return nil }); err != nil {
		log.Println("library: a project's worktrees:", err)
	}
}

// ---- changing -------------------------------------------------------------

// ProjectSkillsOff sets which agents have each of some global skills
// turned off in a project; none gives them back.
func ProjectSkillsOff(dir string, names, agents []string) (*Result, error) {
	return change(func(l *Library) error {
		p := l.project(dir)
		if p == nil {
			return fmt.Errorf("no project %s", dir)
		}
		if len(names) == 0 {
			return fmt.Errorf("no skills given")
		}
		for _, name := range names {
			if l.skill(name) == nil {
				return fmt.Errorf("no skill called %s", name)
			}
		}
		var ids []string
		for _, id := range agents {
			if !slices.Contains(projectSkillOffAgents, id) {
				return fmt.Errorf("MegaPie can't turn a skill off in one project for %s", id)
			}
			ids = set(ids, id, true)
		}
		for _, name := range names {
			if len(ids) == 0 {
				delete(p.SkillsOff, name)
				continue
			}
			if p.SkillsOff == nil {
				p.SkillsOff = map[string][]string{}
			}
			p.SkillsOff[name] = slices.Clone(ids)
		}
		return nil
	})
}
