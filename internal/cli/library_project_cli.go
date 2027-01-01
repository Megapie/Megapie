package cli

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/proc"
	fmt "github.com/yetone/magpie/internal/termsafe/termfmt"
)

const libraryProjectUsage = `megapie library project [--json]      the projects (Library › Projects) and the skills each has
  megapie library project add <dir>         add a folder whose agents can be given library skills
  megapie library project rm <dir> [--keep-files]   take it off; --keep-files leaves what MegaPie put there, yours from then on
  megapie library project skills <dir> [--json]     its skills, for which agents, and where each is placed
  megapie library project skill add <dir> <skill…> [agents=a,b…]   give it skills: by default for the agents its skills
                                     are for already, or, with none yet, every agent here that reads a project's skills
  megapie library project skill rm <dir> <skill…>   take skills out of it
  megapie library project skill agents <dir> <skill> <a,b…|none>   the agents it has the skill for
  megapie library project skill take-over <dir> <path|name>   take one of the project's own skills (.claude/skills/<name>)
                                     into the library for this project alone: its folder becomes the library's, and
                                     megapie places it back for the agents here that read that folder in a project
  megapie library project copy <dir> on|off copies of its skills in place of links to the library's
  megapie library project main-only <dir> on|off keep its set to this checkout: the repository's other worktrees get none of it
  megapie library project plugin [list] <dir> [--json]   the library's plugins and Claude Code's own, and which are on
  megapie library project plugin on <dir> <plugin…> [agents=a,b…]   turn plugins on in it: a library plugin's parts go
                                     where its agents read the project's own (by default the agents its plugins are
                                     for already, or every agent here that reads one); a plugin Claude Code installed
                                     (name@marketplace, or its name alone when only one has it) is turned on in
                                     .claude/settings.local.json, for this project alone
  megapie library project plugin off <dir> <plugin…>   turn them off: only what MegaPie wrote for them comes out
  megapie library project instructions <dir> [--json]   its own instructions, the agents they're for and the files
  megapie library project instructions <dir> text <text…>|--file <f>|-   set them ("" takes them out); written, between
                                     MegaPie's two marker lines, into the project file each agent reads: by default for
                                     the agents the shared instructions are on for, else every agent here that reads one
  megapie library project instructions <dir> agents <a,b…|none>   the agents whose project file they're written into
  megapie library project instructions <dir> with <dir…|none>   the other projects that share them: each takes the
                                     text, and a change to it reaches them all; one left out keeps it as its own
  megapie library project export <dir> [file]   what the project has, and its sources, as JSON (to the file, or printed): no key, sign-in or other project
  megapie library project apply <file|-> <dir>   give a folder (made a project) what an export has: added to what
                                     it has already, so again changes nothing; what this library lacks is named
                                     <dir> may be relative, or "." for the folder you're in. A skill that couldn't be
                                     placed (a folder there that isn't MegaPie's is left as it is) is named, and the
                                     command exits with status 1.
`

// libraryProjectCmd is magpie library project …: the window's Library ›
// Projects page from a terminal (#5193), through the same library calls
// its page makes.
func libraryProjectCmd(args []string) error {
	usage := func() error { return fmt.Errorf("usage:\n  %s", libraryProjectUsage) }
	if len(args) == 0 || len(args) == 1 && (args[0] == "list" || args[0] == "--json") || len(args) == 2 && args[0] == "list" && args[1] == "--json" {
		return listProjects("", slices.Contains(args, "--json"))
	}
	switch sub, rest := args[0], args[1:]; sub {
	case "help", "-h", "--help":
		fmt.Print("  " + libraryProjectUsage)
		return nil
	case "add":
		if len(rest) != 1 || strings.HasPrefix(rest[0], "-") {
			return usage()
		}
		dir, err := library.ProjectPath(rest[0])
		if err != nil {
			return err
		}
		if _, err := library.AddProject(dir); err != nil {
			return err
		}
		fmt.Println(green.Render("✓"), dir, "is a project")
		fmt.Println(muted.Render("  megapie library project skill add " + quoteArg(dir) + " <skill…> gives it skills"))
		return nil
	case "rm", "remove":
		keep := false
		var dirs []string
		for _, a := range rest {
			switch {
			case a == "--keep-files":
				keep = true
			case strings.HasPrefix(a, "-"):
				return usage()
			default:
				dirs = append(dirs, a)
			}
		}
		if len(dirs) != 1 {
			return usage()
		}
		dir, err := projectDir(dirs[0])
		if err != nil {
			return err
		}
		res, err := library.RemoveProject(dir, keep)
		if err != nil {
			return err
		}
		// what couldn't be taken out keeps the project listed
		if p, _ := library.ProjectAt(dir); p != "" {
			for _, p := range library.Failed(res.Problems) {
				printProblem(p)
			}
			return fmt.Errorf("%s stays a project: MegaPie couldn't take everything it placed out of it", dir)
		}
		if keep {
			fmt.Println(green.Render("✓"), dir, "is no project now; what MegaPie put there is left as it is")
		} else {
			fmt.Println(green.Render("✓"), dir, "is no project now; what MegaPie put there is taken out")
		}
		return nil
	case "skills":
		asJSON := slices.Contains(rest, "--json")
		rest = slices.DeleteFunc(slices.Clone(rest), func(a string) bool { return a == "--json" })
		if len(rest) != 1 || strings.HasPrefix(rest[0], "-") {
			return usage()
		}
		dir, err := projectDir(rest[0])
		if err != nil {
			return err
		}
		return listProjects(dir, asJSON)
	case "copy":
		if len(rest) != 2 || strings.HasPrefix(rest[0], "-") || rest[1] != "on" && rest[1] != "off" {
			return usage()
		}
		dir, err := projectDir(rest[0])
		if err != nil {
			return err
		}
		res, err := library.ProjectCopy(dir, rest[1] == "on")
		if err != nil {
			return err
		}
		if err := projectOutcome(dir, nil, res); err != nil {
			return err
		}
		if rest[1] == "on" {
			fmt.Println(green.Render("✓"), dir, "gets copies of its skills, made again whenever the library's skill changes")
		} else {
			fmt.Println(green.Render("✓"), dir, "gets links to the library's skills")
		}
		return nil
	case "main-only", "mainonly":
		if len(rest) != 2 || strings.HasPrefix(rest[0], "-") || rest[1] != "on" && rest[1] != "off" {
			return usage()
		}
		dir, err := projectDir(rest[0])
		if err != nil {
			return err
		}
		res, err := library.ProjectMainOnly(dir, rest[1] == "on")
		if err != nil {
			return err
		}
		if err := projectOutcome(dir, nil, res); err != nil {
			return err
		}
		if rest[1] == "on" {
			fmt.Println(green.Render("✓"), dir, "keeps its set to this checkout: the repository's other worktrees get none of it")
		} else {
			fmt.Println(green.Render("✓"), dir, "is followed by the repository's other worktrees again")
		}
		return nil
	case "skill":
		if len(rest) == 0 {
			return usage()
		}
		return projectSkillCmd(rest[0], rest[1:], usage)
	case "plugin", "plugins":
		return projectPluginCmd(rest, usage)
	case "instructions", "instr":
		return projectInstrCmd(rest, usage)
	case "export":
		return projectExportCmd(rest, usage)
	case "apply", "import":
		return projectApplyCmd(rest, usage)
	}
	return fmt.Errorf("no library project command %q\n  %s", args[0], libraryProjectUsage)
}

func projectSkillCmd(verb string, rest []string, usage func() error) error {
	if len(rest) < 2 || strings.HasPrefix(rest[0], "-") {
		return usage()
	}
	dir, err := projectDir(rest[0])
	if err != nil {
		return err
	}
	v, err := library.Read(nil)
	if err != nil {
		return err
	}
	p := projectView(v, dir)
	if p == nil {
		return fmt.Errorf("%s isn't a project", dir)
	}
	switch verb {
	case "add":
		var names, agents []string
		given := false
		for _, a := range rest[1:] {
			if s, ok := strings.CutPrefix(a, "agents="); ok {
				if agents, err = projectAgents(s); err != nil {
					return err
				}
				given = true
				continue
			}
			if strings.HasPrefix(a, "-") {
				return usage()
			}
			names = addOnce(names, a)
		}
		if len(names) == 0 {
			return usage()
		}
		if !given {
			agents = defaultProjectAgents(v, p)
		}
		if len(agents) == 0 {
			return fmt.Errorf("no agent here reads a project's skills: name them with agents=a,b…")
		}
		res, err := library.ProjectSkills(dir, names, agents)
		if err != nil {
			return err
		}
		return projectOutcome(dir, names, res)
	case "rm", "remove":
		var names []string
		for _, a := range rest[1:] {
			if strings.HasPrefix(a, "-") {
				return usage()
			}
			if _, ok := p.Skills[a]; !ok {
				return fmt.Errorf("%s has no skill %s", dir, a)
			}
			names = addOnce(names, a)
		}
		res, err := library.ProjectSkills(dir, names, nil)
		if err != nil {
			return err
		}
		if err := projectOutcome(dir, nil, res); err != nil {
			return err
		}
		fmt.Println(green.Render("✓"), strings.Join(names, ", "), "taken out of", dir)
		return nil
	case "agents":
		if len(rest) != 3 || strings.HasPrefix(rest[1], "-") || strings.HasPrefix(rest[2], "-") {
			return usage()
		}
		agents, err := projectAgents(rest[2])
		if err != nil {
			return err
		}
		res, err := library.ProjectSkill(dir, rest[1], agents)
		if err != nil {
			return err
		}
		if len(agents) == 0 {
			if err := projectOutcome(dir, nil, res); err != nil {
				return err
			}
			fmt.Println(green.Render("✓"), rest[1], "taken out of", dir)
			return nil
		}
		return projectOutcome(dir, []string{rest[1]}, res)
	case "take-over", "takeover", "adopt":
		if len(rest) != 2 || strings.HasPrefix(rest[1], "-") {
			return usage()
		}
		rel, err := ownSkillPath(p, rest[1])
		if err != nil {
			return err
		}
		res, err := library.ProjectSkillTakeOver(dir, rel)
		if err != nil {
			return err
		}
		return projectOutcome(dir, []string{path.Base(rel)}, res)
	}
	return fmt.Errorf("no library project skill command %q\n  %s", verb, libraryProjectUsage)
}

// ownSkillPath is the path in the project of its own skill typed: the
// path itself (.claude/skills/pdf), or a name one of its own skills alone
// goes by, its folder's or its SKILL.md's.
func ownSkillPath(p *library.ProjectView, typed string) (string, error) {
	rows := p.Own["skills"]
	typed = strings.TrimSuffix(filepath.ToSlash(typed), "/")
	var found []string
	for _, r := range rows {
		if r.Path == typed {
			return r.Path, nil
		}
		if !strings.Contains(typed, "/") && (path.Base(r.Path) == typed || r.Name == typed) {
			found = append(found, r.Path)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", fmt.Errorf("%s has no skill of its own called %s: megapie library project skills %s lists them", p.Dir, typed, quoteArg(p.Dir))
	}
	return "", fmt.Errorf("%s has %s: name one by its path", typed, strings.Join(found, ", "))
}

// addOnce adds s to a list once, in the order given.
func addOnce(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}

// projectDir is the listed folder of the project typed, or why there's none.
func projectDir(typed string) (string, error) {
	dir, err := library.ProjectAt(typed)
	if err != nil {
		return "", err
	}
	if dir == "" {
		abs, _ := library.ProjectPath(typed)
		return "", fmt.Errorf("%s isn't a project: megapie library project add %s adds it", abs, quoteArg(abs))
	}
	return dir, nil
}

// projectAgents is a comma list of agents (none for no agent), each by its
// id, refused when magpie knows of no folder it reads a project's skills
// from.
func projectAgents(s string) ([]string, error) {
	ids, err := libraryAgents(s, "skills")
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if library.ProjectSkillsDir(id) == "" {
			return nil, fmt.Errorf("MegaPie knows of no folder %s reads a project's skills from", id)
		}
	}
	return ids, nil
}

// defaultProjectAgents is who a skill added with no agents= is for, as on
// the page's Skills menu: the agents the project's skills are for already,
// or, in a project with none yet, every agent here that reads a project's
// skills.
func defaultProjectAgents(v *library.View, p *library.ProjectView) []string {
	var all []string
	for _, a := range v.Agents {
		if a.ProjectSkills != "" && !a.Gone {
			all = append(all, a.ID)
		}
	}
	var used []string
	for _, ids := range p.Skills {
		for _, id := range ids {
			if slices.Contains(all, id) && !slices.Contains(used, id) {
				used = append(used, id)
			}
		}
	}
	if len(used) > 0 {
		sort.Strings(used)
		return used
	}
	var out []string
	for _, a := range v.Agents {
		if slices.Contains(all, a.ID) {
			out = append(out, a.ID)
		}
	}
	return out
}

func projectView(v *library.View, dir string) *library.ProjectView {
	for i := range v.Projects {
		if v.Projects[i].Dir == dir {
			return &v.Projects[i]
		}
	}
	return nil
}

// projectOutcome says, for each skill named, where it was placed or why
// it wasn't, and the project's own problem; one not placed is an error,
// for a script to tell "installed" from "left as it is" by the status.
func projectOutcome(dir string, names []string, res *library.Result) error {
	v, err := library.Read(res.Problems)
	if err != nil {
		return err
	}
	p := projectView(v, dir)
	if p == nil {
		return fmt.Errorf("%s isn't a project", dir)
	}
	if why := p.Problems[""]; why != "" {
		fmt.Println(amber.Render("!"), dir+":", why)
	}
	var unplaced []string
	for _, n := range names {
		placed, why := skillPlaces(p, n)
		if why != "" {
			unplaced = append(unplaced, n)
			fmt.Println(amber.Render("!"), n, muted.Render("not placed:"), why)
			continue
		}
		fmt.Println(green.Render("✓"), n, "→", strings.Join(p.Skills[n], ", "), muted.Render(strings.Join(placed, " ")))
	}
	if len(unplaced) > 0 {
		return fmt.Errorf("%s not placed in %s", strings.Join(unplaced, ", "), dir)
	}
	return nil
}

// skillPlaces are the entries of a project's skill magpie placed, and,
// for one its agents should have and don't, why.
func skillPlaces(p *library.ProjectView, name string) (placed []string, why string) {
	want := map[string]bool{}
	for _, id := range p.Skills[name] {
		if d := library.ProjectSkillsDir(id); d != "" {
			want[d+"/"+name] = true
		}
	}
	for e := range want {
		if slices.Contains(p.Placed, e) {
			placed = append(placed, e)
		}
	}
	sort.Strings(placed)
	if why = p.Problems[name]; why == "" && len(placed) < len(want) {
		why = "not in the project (megapie library sync says why)"
	}
	return placed, why
}

// listProjects prints the projects, or one, with their skills.
func listProjects(dir string, asJSON bool) error {
	v, err := library.Read(nil)
	if err != nil {
		return err
	}
	ps := v.Projects
	if dir != "" {
		p := projectView(v, dir)
		if p == nil {
			return fmt.Errorf("%s isn't a project", dir)
		}
		ps = []library.ProjectView{*p}
	}
	if asJSON {
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("", "  ")
		if dir != "" {
			return e.Encode(ps[0])
		}
		return e.Encode(ps)
	}
	if len(ps) == 0 {
		fmt.Println(muted.Render("No projects yet · megapie library project add <dir>"))
		return nil
	}
	for _, p := range ps {
		head := bold.Render(p.Name) + " " + muted.Render(p.Dir)
		if p.Missing {
			head += " " + amber.Render("(the folder is gone)")
		} else if p.Copy {
			head += " " + muted.Render("(copies)")
		}
		fmt.Println(head)
		names := make([]string, 0, len(p.Skills))
		for n := range p.Skills {
			names = append(names, n)
		}
		sort.Strings(names)
		if len(names) == 0 {
			fmt.Println(" ", muted.Render("no skills yet · megapie library project skill add "+quoteArg(p.Dir)+" <skill…>"))
		}
		for _, n := range names {
			placed, why := skillPlaces(&p, n)
			if why != "" {
				fmt.Printf("  %s %s → %s %s\n", amber.Render("!"), bold.Render(n), strings.Join(p.Skills[n], ", "), muted.Render(why))
				continue
			}
			fmt.Printf("  %s → %s %s\n", bold.Render(n), strings.Join(p.Skills[n], ", "), muted.Render(strings.Join(placed, " ")))
		}
		// the project's own, which magpie didn't place: skill take-over
		// makes one the library's, for this project alone
		if own := p.Own["skills"]; dir != "" && len(own) > 0 {
			fmt.Println(" ", muted.Render("the project's own · megapie library project skill take-over "+quoteArg(p.Dir)+" <path>"))
			for _, r := range own {
				fmt.Printf("  %s %s\n", bold.Render(r.Name), muted.Render(r.Path))
			}
		}
	}
	return nil
}

// quoteArg is an argument as a shell takes it back, PowerShell on Windows.
func quoteArg(s string) string { return quoteArgFor(s, runtime.GOOS) }

func quoteArgFor(s, goos string) string {
	special := " \t\r\n'\"$`\\!*?[]{}()&;|<>#~"
	if goos == "windows" {
		special += ",@%^‘’‚‛“”„"
	}
	if s != "" && !strings.ContainsAny(s, special) && !strings.ContainsFunc(s, unicode.IsControl) {
		return s
	}
	if goos != "windows" {
		return proc.ShellQuote(s)
	}
	// cmd.exe knows double quotes alone: those, where PowerShell reads all
	// of it as it is
	if s != "" && !strings.ContainsAny(s, "\r\n\"$`%!“”„") && !strings.HasSuffix(s, `\`) {
		return `"` + s + `"`
	}
	return proc.PowerShellQuote(s)
}

// projectInstrCmd is magpie library project instructions …: the project's
// own instructions, as the Instructions page's project card sets them.
func projectInstrCmd(rest []string, usage func() error) error {
	asJSON := slices.Contains(rest, "--json")
	rest = slices.DeleteFunc(slices.Clone(rest), func(a string) bool { return a == "--json" })
	if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
		return usage()
	}
	dir, err := projectDir(rest[0])
	if err != nil {
		return err
	}
	if len(rest) == 1 {
		return showProjectInstr(dir, asJSON)
	}
	var c library.ProjectInstr
	switch rest[1] {
	case "text":
		var text string
		switch args := rest[2:]; {
		case len(args) == 1 && args[0] == "-":
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				return err
			}
			text = string(b)
		case len(args) == 2 && args[0] == "--file":
			b, err := os.ReadFile(args[1])
			if err != nil {
				return err
			}
			text = string(b)
		case len(args) > 0 && !strings.HasPrefix(args[0], "-"):
			text = strings.Join(args, " ")
		default:
			return usage()
		}
		c.Text = &text
		// the first text a project gets goes to the agents the shared
		// instructions are on for, as the page's card does it
		v, err := library.Read(nil)
		if err != nil {
			return err
		}
		if p := projectView(v, dir); p != nil && len(p.InstrAgents) == 0 && strings.TrimSpace(text) != "" {
			ids := defaultInstrAgents(v)
			if len(ids) == 0 {
				return fmt.Errorf("no agent here reads a project's instructions file MegaPie knows of")
			}
			c.Agents = &ids
		}
	case "agents":
		if len(rest) != 3 {
			return usage()
		}
		ids, err := projectInstrAgents(rest[2])
		if err != nil {
			return err
		}
		c.Agents = &ids
	case "with":
		if len(rest) < 3 {
			return usage()
		}
		dirs := []string{}
		if len(rest) != 3 || rest[2] != "none" {
			for _, a := range rest[2:] {
				d, err := projectDir(a)
				if err != nil {
					return err
				}
				dirs = addOnce(dirs, d)
			}
		}
		c.With = &dirs
	default:
		return usage()
	}
	res, err := library.ProjectInstructions(dir, c)
	if err != nil {
		return err
	}
	v, err := library.Read(res.Problems)
	if err != nil {
		return err
	}
	p := projectView(v, dir)
	if p == nil {
		return fmt.Errorf("%s isn't a project", dir)
	}
	if why := p.Problems["instructions"]; why != "" {
		return fmt.Errorf("%s: %s", dir, why)
	}
	if p.Instr == "" || len(p.InstrAgents) == 0 {
		fmt.Println(green.Render("✓"), dir, "has no instructions of its own in its files now")
		return nil
	}
	fmt.Println(green.Render("✓"), dir, "→", strings.Join(p.InstrAgents, ", "), muted.Render(strings.Join(p.InstrFiles, " ")))
	if len(p.InstrWith) > 0 {
		fmt.Println(muted.Render("shared with " + strings.Join(p.InstrWith, ", ")))
	}
	return nil
}

func showProjectInstr(dir string, asJSON bool) error {
	v, err := library.Read(nil)
	if err != nil {
		return err
	}
	p := projectView(v, dir)
	if p == nil {
		return fmt.Errorf("%s isn't a project", dir)
	}
	if asJSON {
		e := json.NewEncoder(os.Stdout)
		e.SetIndent("", "  ")
		return e.Encode(map[string]any{"dir": p.Dir, "text": p.Instr, "agents": p.InstrAgents, "files": p.InstrFiles, "with": p.InstrWith})
	}
	if p.Instr == "" {
		fmt.Println(muted.Render("No instructions of its own · megapie library project instructions " + quoteArg(dir) + " text <text…>"))
		return nil
	}
	if len(p.InstrAgents) == 0 {
		fmt.Println(muted.Render("for no agent · megapie library project instructions " + quoteArg(dir) + " agents <a,b…>"))
	} else {
		fmt.Println(bold.Render(strings.Join(p.InstrAgents, ", ")), muted.Render(strings.Join(p.InstrFiles, " ")))
	}
	if len(p.InstrWith) > 0 {
		fmt.Println(muted.Render("shared with " + strings.Join(p.InstrWith, ", ")))
	}
	if why := p.Problems["instructions"]; why != "" {
		fmt.Println(amber.Render("!"), why)
	}
	fmt.Println(p.Instr)
	return nil
}

// projectInstrAgents is a comma list of agents (none for no agent), each
// by its id or name, refused when magpie knows of no file it reads a
// project's instructions from.
func projectInstrAgents(s string) ([]string, error) {
	out := []string{}
	for _, a := range agentList(s) {
		id := strings.ToLower(a)
		if library.ProjectInstrFile(id) == "" {
			if t, err := library.Takes(a, "skills"); err == nil {
				id = t
			}
		}
		if library.ProjectInstrFile(id) == "" {
			return nil, fmt.Errorf("MegaPie knows of no file %s reads a project's instructions from", a)
		}
		out = addOnce(out, id)
	}
	return out, nil
}

// defaultInstrAgents is who a project's first instructions are for: the
// agents here that read a project's instructions and have the shared ones
// on, else every one of them here.
func defaultInstrAgents(v *library.View) []string {
	var all, on []string
	for _, a := range v.Agents {
		if a.ProjectInstructions != "" && !a.Gone {
			all = append(all, a.ID)
		}
	}
	if v.Instructions != nil {
		for _, a := range v.Instructions.Agents {
			if a.On && slices.Contains(all, a.Agent) {
				on = append(on, a.Agent)
			}
		}
	}
	if len(on) > 0 {
		return on
	}
	return all
}
