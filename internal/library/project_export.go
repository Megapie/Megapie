package library

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// A project's choices carried to another folder, on this computer or
// another (#7278): magpie library project export writes them, apply gives
// them to a folder named there. Only what the project wants travels: the
// library's skills and plugins it has and for
// which agents, the Claude Code plugins it turns on, its
// own instructions. What magpie placed and wrote in the first folder (its
// ownership records) stays behind: the second folder's are made there, by
// the same writers the Library page uses. No key, sign-in or other project
// goes with it.
//
// ProjectExportKind is what an export file says it is.
const ProjectExportKind = "magpie-project"

type ProjectExport struct {
	Kind    string `json:"kind"`
	Version int    `json:"version"`
	// Dir is the folder it was taken from, for the reader alone: apply
	// gives the choices to the folder it's told
	Dir           string              `json:"dir,omitempty"`
	Copy          bool                `json:"copy,omitempty"`
	Skills        map[string][]string `json:"skills,omitempty"`
	Plugins       map[string][]string `json:"plugins,omitempty"`
	ClaudePlugins []string            `json:"claudePlugins,omitempty"`
	SkillsOff     map[string][]string `json:"skillsOff,omitempty"`
	Instr         string              `json:"instr,omitempty"`
	InstrAgents   []string            `json:"instrAgents,omitempty"`
	Need          ExportNeeds         `json:"need"`
}

// ExportNeeds are the library's things an export's choices name.
type ExportNeeds struct {
	// Skills and Plugins are their sources, "" for one kept only here
	Skills  map[string]string `json:"skills,omitempty"`
	Plugins map[string]string `json:"plugins,omitempty"`
}

// ExportProject is a project's choices and what they need of the library.
func ExportProject(dir string) (*ProjectExport, error) {
	l, err := loadLocked()
	if err != nil {
		return nil, err
	}
	p := l.project(dir)
	if p == nil {
		return nil, fmt.Errorf("no project %s", dir)
	}
	e := &ProjectExport{
		Kind: ProjectExportKind, Version: 1, Dir: p.Dir, Copy: p.Copy,
		Skills:  maps.Clone(p.Skills),
		Plugins: maps.Clone(p.Plugins), ClaudePlugins: slices.Clone(p.ClaudePlugins),
		SkillsOff: maps.Clone(p.SkillsOff),
		Instr:     p.Instr, InstrAgents: slices.Clone(p.InstrAgents),
	}
	for _, n := range slices.Sorted(maps.Keys(p.Skills)) {
		if e.Need.Skills == nil {
			e.Need.Skills = map[string]string{}
		}
		e.Need.Skills[n] = ""
		if s := l.skill(n); s != nil && s.Source.remote() {
			e.Need.Skills[n] = s.Source.String()
		}
	}
	for _, n := range slices.Sorted(maps.Keys(p.Plugins)) {
		if e.Need.Plugins == nil {
			e.Need.Plugins = map[string]string{}
		}
		e.Need.Plugins[n] = ""
		if pl := l.plugin(n); pl != nil && !isLocalPath(pl.Source) {
			e.Need.Plugins[n] = pl.Source
		}
	}
	return e, nil
}

// isLocalPath is whether a source names a folder on this computer, which
// another can't reach.
func isLocalPath(s string) bool {
	return s == "" || filepath.IsAbs(s) || strings.HasPrefix(s, ".") || strings.HasPrefix(s, "~") ||
		len(s) > 1 && s[1] == ':' // C:\…
}

// ProjectApplied is what ApplyProject did: Saved the hooks and subagents it put
// in the library from the export, Missing what it left out and why, Res
// each write's outcome.
type ProjectApplied struct {
	Saved   []string
	Missing []string
	Res     []*Result
}

// ApplyProject gives a folder the choices of an export, adding it as a
// project first when it isn't one. A choice the folder has already keeps
// its agents and gains the export's; nothing it has is taken away, so
// applying again changes nothing.
func ApplyProject(dir string, e *ProjectExport) (*ProjectApplied, error) {
	if e == nil || e.Kind != ProjectExportKind {
		return nil, errors.New("not a project export (megapie library project export writes one)")
	}
	if e.Version != 1 {
		return nil, fmt.Errorf("a project export of version %d, newer than this MegaPie reads", e.Version)
	}
	out := &ProjectApplied{}
	add := func(res *Result, err error, what string) {
		if res != nil {
			out.Res = append(out.Res, res)
		}
		if err != nil {
			out.Missing = append(out.Missing, what+": "+err.Error())
		}
	}
	if at, err := ProjectAt(dir); err != nil {
		return nil, err
	} else if at == "" {
		res, err := AddProject(dir)
		if err != nil {
			return nil, err
		}
		out.Res = append(out.Res, res)
	}
	l, err := loadLocked()
	if err != nil {
		return nil, err
	}
	p := l.project(dir)
	if p == nil {
		return nil, fmt.Errorf("no project %s", dir)
	}
	// the export's agents, and those the folder has the thing for already
	both := func(have map[string][]string, name string, want []string) []string {
		a := slices.Clone(have[name])
		for _, id := range want {
			a = set(a, id, true)
		}
		return a
	}
	lacks := func(kind, name, source string) {
		m := fmt.Sprintf("%s %s: not in this library", kind, name)
		if source != "" {
			m += " (install it from " + source + ")"
		}
		out.Missing = append(out.Missing, m)
	}
	if e.Copy && !p.Copy {
		res, err := ProjectCopy(dir, true)
		add(res, err, "copies")
	}
	for _, n := range slices.Sorted(maps.Keys(e.Skills)) {
		if l.skill(n) == nil {
			lacks("skill", n, e.Need.Skills[n])
			continue
		}
		res, err := ProjectSkills(dir, []string{n}, both(p.Skills, n, e.Skills[n]))
		add(res, err, "skill "+n)
	}
	for _, n := range slices.Sorted(maps.Keys(e.Plugins)) {
		if l.plugin(n) == nil {
			lacks("plugin", n, e.Need.Plugins[n])
			continue
		}
		res, err := ProjectPlugin(dir, n, both(p.Plugins, n, e.Plugins[n]))
		add(res, err, "plugin "+n)
	}
	for _, id := range e.ClaudePlugins {
		if slices.Contains(p.ClaudePlugins, id) {
			continue
		}
		res, err := ProjectClaudePlugin(dir, id, true)
		add(res, err, "Claude Code plugin "+id)
	}
	for _, n := range slices.Sorted(maps.Keys(e.SkillsOff)) {
		if l.skill(n) == nil {
			continue
		}
		res, err := ProjectSkillsOff(dir, []string{n}, both(p.SkillsOff, n, e.SkillsOff[n]))
		add(res, err, "skill "+n+" off")
	}
	if e.Instr != "" && p.Instr == "" {
		text, agents := e.Instr, slices.Clone(e.InstrAgents)
		res, err := ProjectInstructions(dir, ProjectInstr{Text: &text, Agents: &agents})
		add(res, err, "instructions")
	}
	return out, nil
}
