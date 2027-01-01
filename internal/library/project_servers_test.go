package library

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/jsonc"
)

// What a Magpie that gave projects MCP servers of their own left of one: its
// records in library.json, and the files it wrote for them, PROJ being the
// project's folder.
var magpieProjects = []struct {
	name, records string
	files, after  map[string]string // a file's text, "" for one that goes
}{
	{
		"servers of its own",
		`"made": [".codex"], "servers": {"notes": ["claude", "codex"]}, "wrote": {".codex/config.toml": ["notes"], ".mcp.json": ["notes"]}, "madeFiles": [".codex/config.toml", ".mcp.json"]`,
		map[string]string{
			"PROJ/.mcp.json":          `{"mcpServers": {"notes": {"type": "stdio", "command": "/usr/bin/true", "args": [], "env": {"DO_NOT_TRACK": "1"}}}}`,
			"PROJ/.codex/config.toml": "[mcp_servers.notes]\ncommand = \"/usr/bin/true\"\nargs = []\nenv = { DO_NOT_TRACK = \"1\" }\n",
		},
		map[string]string{"PROJ/.mcp.json": "", "PROJ/.codex": ""},
	},
	{
		"servers beside the user's",
		`"servers": {"notes": ["claude", "codex", "opencode"]}, "wrote": {".codex/config.toml": ["notes"], ".mcp.json": ["notes"], "opencode.jsonc": ["notes"]}`,
		map[string]string{
			"PROJ/.mcp.json":          "{\n  // the team's\n  \"mcpServers\": {\"team\": {\"command\": \"team\"}, \"notes\": {\"command\": \"/usr/bin/true\"}}\n}\n",
			"PROJ/.codex/config.toml": "model = \"gpt\"\n\n[mcp_servers.team]\ncommand = \"team\"\n\n[mcp_servers.notes]\ncommand = \"/usr/bin/true\"\n",
			"PROJ/opencode.jsonc":     "{\n  // the team's\n  \"mcp\": {\"notes\": {\"type\": \"local\", \"command\": [\"/usr/bin/true\"]}},\n  \"model\": \"gpt\"\n}\n",
		},
		map[string]string{
			"PROJ/.mcp.json":          "{\n  // the team's\n  \"mcpServers\": {\"team\": {\"command\": \"team\"}}\n}\n",
			"PROJ/.codex/config.toml": "model = \"gpt\"\n\n[mcp_servers.team]\ncommand = \"team\"\n",
			"PROJ/opencode.jsonc":     "{\n  // the team's\n  \"mcp\": {},\n  \"model\": \"gpt\"\n}\n",
		},
	},
	{
		"a server of the Library's turned off for Codex",
		`"made": [".codex"], "madeFiles": [".codex/config.toml"], "serversOff": {"notes": ["codex"]}, "codexOff": ["notes"]`,
		map[string]string{"PROJ/.codex/config.toml": "[mcp_servers.notes]\nenabled = false\n"},
		map[string]string{"PROJ/.codex": ""},
	},
	{
		"one turned off in the user's own config.toml",
		`"serversOff": {"notes": ["codex"]}, "codexOff": ["notes"]`,
		map[string]string{"PROJ/.codex/config.toml": "model = \"gpt\"\n\n[mcp_servers.notes]\nenabled = false\n"},
		map[string]string{"PROJ/.codex/config.toml": "model = \"gpt\"\n"},
	},
	{
		"one turned off for Claude Code",
		`"serversOff": {"notes": ["claude"]}, "claude": {"root": "PROJ", "off": ["notes"]}`,
		map[string]string{".claude.json": `{"projects": {"PROJ": {"allowedTools": ["Bash"], "mcpServers": {}, "disabledMcpServers": ["mine", "notes"]}}}`},
		map[string]string{".claude.json": `{"projects": {"PROJ": {"allowedTools": ["Bash"], "mcpServers": {}, "disabledMcpServers": ["mine"]}}}`},
	},
	{
		"the router's entries of its own",
		`"made": [".codex"], "wrote": {".codex/config.toml": ["magpie"]}, "startup": {".codex/config.toml": {"magpie": 50}}, "madeFiles": [".codex/config.toml"], "serversOff": {"notes": ["claude", "codex"]}, "claude": {"root": "PROJ", "servers": ["magpie"], "off": ["notes"]}`,
		map[string]string{
			"PROJ/.codex/config.toml": "[mcp_servers.magpie]\n# magpie: points at magpie's local gateway\nurl = \"http://127.0.0.1:3425/mcp/magpie/hub/codex~58339f97eafd\"\nstartup_timeout_sec = 50\n",
			".claude.json":            `{"projects": {"PROJ": {"mcpServers": {"magpie": {"type": "http", "url": "http://127.0.0.1:3425/mcp/magpie/hub/claude~58339f97eafd"}, "mine": {"command": "mine"}}, "disabledMcpServers": ["notes"]}}}`,
		},
		map[string]string{
			"PROJ/.codex":  "",
			".claude.json": `{"projects": {"PROJ": {"mcpServers": {"mine": {"command": "mine"}}, "disabledMcpServers": []}}}`,
		},
	},
}

// magpieProject is a sandbox as MegaPie finds it with a project in git that
// Magpie left so: the project's folder, and at, a path with PROJ in it.
func magpieProject(t *testing.T, records string, files map[string]string) (proj string, at func(string) string) {
	t.Helper()
	h := sandbox(t)
	proj = filepath.Join(h, "app")
	write(t, filepath.Join(proj, "main.go"), "package main\n")
	gitInit(t, proj)
	quoted, _ := json.Marshal(filepath.ToSlash(proj))
	in := func(s string) string { return strings.ReplaceAll(s, "PROJ", strings.Trim(string(quoted), `"`)) }
	at = func(name string) string {
		if rel, ok := strings.CutPrefix(name, "PROJ"); ok {
			return proj + filepath.FromSlash(rel)
		}
		return filepath.Join(h, name)
	}
	for name, text := range files {
		write(t, at(name), in(text))
	}
	dir, _ := json.Marshal(proj)
	write(t, path(), `{"mcp": [{"name": "notes", "transport": "stdio", "command": "/usr/bin/true"}], "projects": [{"dir": `+string(dir)+`, `+in(records)+`}]}`)
	return proj, at
}

// reads fails unless each file reads so, JSON by what it says and the
// user's comment in it.
func reads(t *testing.T, when string, proj string, at func(string) string, files map[string]string) {
	t.Helper()
	quoted, _ := json.Marshal(filepath.ToSlash(proj))
	for name, want := range files {
		want = strings.ReplaceAll(want, "PROJ", strings.Trim(string(quoted), `"`))
		got := readText(at(name))
		want = strings.TrimSpace(want)
		if want == "" {
			if _, err := os.Lstat(at(name)); !os.IsNotExist(err) {
				t.Errorf("%s: %s is still there: %s", when, name, got)
			}
			continue
		}
		if strings.Contains(name, ".json") {
			var a, b any
			if json.Unmarshal(jsonc.ToJSON([]byte(got)), &a) == nil && json.Unmarshal(jsonc.ToJSON([]byte(want)), &b) == nil &&
				reflect.DeepEqual(a, b) && strings.Contains(got, "// the team's") == strings.Contains(want, "// the team's") {
				continue
			}
		}
		if got != want {
			t.Errorf("%s: %s reads\n%s\nwant\n%s", when, name, got, want)
		}
	}
}

// projectShown is the project as the page shows it, nil for none.
func projectShown(t *testing.T, proj string) *ProjectView {
	t.Helper()
	v, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(v.Projects, func(p ProjectView) bool { return p.Dir == proj }); i >= 0 {
		return &v.Projects[i]
	}
	return nil
}

// What Magpie wrote for a project's servers stays as it is while the project
// does, through every sync and change, and all of it comes out as the project
// is removed; nothing of the user's does.
func TestRemoveProjectMagpieGaveServers(t *testing.T) {
	for _, c := range magpieProjects {
		t.Run(c.name, func(t *testing.T) {
			proj, at := magpieProject(t, c.records, c.files)
			ok(t)(Sync())
			ok(t)(SaveServer("", Server{Name: "other", Transport: "stdio", Command: "other"}))
			reads(t, "while it is a project", proj, at, c.files)
			if p := projectShown(t, proj); p == nil || !p.Holds {
				t.Errorf("the page is told %+v", p)
			}

			ok(t)(RemoveProject(proj, false))
			if projectShown(t, proj) != nil {
				t.Error("it is still a project")
			}
			reads(t, "removed", proj, at, c.after)
		})
	}
}

const (
	itsOwn = `"servers": {"notes": ["claude"]}, "wrote": {".mcp.json": ["notes"]}, "madeFiles": [".mcp.json"]`
	notes  = `{"mcpServers": {"notes": {"command": "/usr/bin/true"}}}`
)

// magpieWorktree is a project Magpie gave servers in another worktree of its
// repository too, PROJ-fix.
func magpieWorktree(t *testing.T, files map[string]string) (proj string, at func(string) string) {
	t.Helper()
	proj, at = magpieProject(t, itsOwn+`, "trees": [{"dir": "PROJ-fix", `+itsOwn+`}]`, files)
	own := filepath.Join(proj, ".git", "worktrees", "app-fix")
	write(t, filepath.Join(own, "gitdir"), filepath.Join(proj+"-fix", ".git")+"\n")
	write(t, filepath.Join(own, "commondir"), "../..\n")
	write(t, filepath.Join(proj+"-fix", ".git"), "gitdir: "+own+"\n")
	return proj, at
}

// Another worktree of the project's repository was given them too.
func TestRemoveProjectMagpieGaveServersInAWorktree(t *testing.T) {
	wrote := map[string]string{"PROJ/.mcp.json": notes, "PROJ-fix/.mcp.json": notes}
	for _, c := range []struct {
		name  string
		leave func(proj string) (*Result, error)
		after map[string]string
	}{
		{"the project is removed", func(proj string) (*Result, error) { return RemoveProject(proj, false) },
			map[string]string{"PROJ/.mcp.json": "", "PROJ-fix/.mcp.json": ""}},
		{"the project is kept to its own checkout", func(proj string) (*Result, error) { return ProjectMainOnly(proj, true) },
			map[string]string{"PROJ/.mcp.json": notes, "PROJ-fix/.mcp.json": ""}},
	} {
		t.Run(c.name, func(t *testing.T) {
			proj, at := magpieWorktree(t, wrote)
			ok(t)(Sync())
			reads(t, "while it follows the project", proj, at, wrote)
			ok(t)(c.leave(proj))
			reads(t, "after", proj, at, c.after)
		})
	}
}

// A project whose files MegaPie can't take its part out of, there or in
// another worktree, stays one, and the removal says why; tried again once it
// can, it goes.
func TestRemoveProjectThatStays(t *testing.T) {
	for _, broken := range []string{"PROJ/.mcp.json", "PROJ-fix/.mcp.json"} {
		t.Run(broken, func(t *testing.T) {
			proj, at := magpieWorktree(t, map[string]string{"PROJ/.mcp.json": notes, "PROJ-fix/.mcp.json": notes})
			write(t, at(broken), `{"mcpServers": {"notes": {"command": "/usr/bin/true"}, `)
			res, err := RemoveProject(proj, false)
			if err != nil {
				t.Fatal(err)
			}
			if projectShown(t, proj) == nil {
				t.Error("it is no project any more")
			}
			if !slices.ContainsFunc(Failed(res.Problems), func(p Problem) bool { return strings.Contains(p.Error, at(broken)) }) {
				t.Errorf("the removal says %+v", res.Problems)
			}
			write(t, at(broken), notes)
			ok(t)(RemoveProject(proj, false))
			if projectShown(t, proj) != nil {
				t.Error("it is still a project")
			}
			gone(t, at(broken))
		})
	}
}

// An entry the user changed is in the backups once it is taken out.
func TestRemoveProjectKeepsAnEditedServer(t *testing.T) {
	proj, _ := magpieProject(t, itsOwn, map[string]string{"PROJ/.mcp.json": `{"mcpServers": {"notes": {"command": "/usr/bin/true", "args": ["--edited-by-hand"]}}}`})
	ok(t)(RemoveProject(proj, false))
	if !backedUp(t, "--edited-by-hand") {
		t.Error("the backups haven't the edit")
	}
}

// A MegaPie from before saved the project with no record of its servers, only
// of the files Magpie made for them. Whose the entries are can't be told any
// more: they stay, and the project can be removed.
func TestRemoveProjectWithoutItsServersRecord(t *testing.T) {
	wrote := map[string]string{"PROJ/.mcp.json": notes}
	proj, at := magpieProject(t, `"madeFiles": [".codex/config.toml", ".mcp.json"]`, wrote)
	ok(t)(RemoveProject(proj, false))
	if projectShown(t, proj) != nil {
		t.Error("it is still a project")
	}
	reads(t, "removed", proj, at, wrote)
}

// The project's folder is gone, Claude Code's record of it isn't.
func TestRemoveProjectGoneThatMagpieTurnedAServerOffIn(t *testing.T) {
	proj, at := magpieProject(t, `"serversOff": {"notes": ["claude"]}, "claude": {"root": "PROJ", "off": ["notes"]}`,
		map[string]string{".claude.json": `{"projects": {"PROJ": {"disabledMcpServers": ["mine", "notes"]}}}`})
	if err := os.RemoveAll(proj); err != nil {
		t.Fatal(err)
	}
	ok(t)(RemoveProject(proj, false))
	reads(t, "removed", proj, at, map[string]string{".claude.json": `{"projects": {"PROJ": {"disabledMcpServers": ["mine"]}}}`})
}

// The page offers to keep a project's files while MegaPie has any there.
func TestProjectHoldsWhatItWasGiven(t *testing.T) {
	_, proj := projectLib(t)
	for _, c := range []struct {
		agents []string
		holds  bool
	}{{nil, false}, {[]string{"claude"}, true}, {nil, false}} {
		ok(t)(ProjectSkill(proj, "pdf", c.agents))
		if got := projectShown(t, proj).Holds; got != c.holds {
			t.Errorf("given to %v it holds something: %v", c.agents, got)
		}
	}
}
