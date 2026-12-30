package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/settings"
)

// ggbr on Discord: the Instructions tab listed Antigravity and Antigravity
// CLI as two rows of the one GEMINI.md they read. Agents reading one
// file are one row, named for all of them; switching it on or off writes
// the file once, and the row is on while the file holds the part of any
// of them. The same for Claude Code and cc-haha's CLAUDE.md.
func TestOneInstructionsRowAFile(t *testing.T) {
	cases := []struct {
		name, file, row string
		ids             []string
		setup           func(t *testing.T, h string)
	}{
		{"antigravity", ".gemini/GEMINI.md", "Gemini CLI · Antigravity · Antigravity CLI", []string{"agy", "antigravity", "gemini"}, func(t *testing.T, h string) {
			agyHere(t, h)
			write(t, filepath.Join(h, ".gemini/antigravity/agyhub_summaries_proto.pb"), "x")
		}},
		{"cc-haha", ".claude/CLAUDE.md", "cc-haha · Claude Code", []string{"cc-haha", "claude"}, func(t *testing.T, h string) {
			write(t, filepath.Join(h, ".claude", "cc-haha", "providers.json"), `{"schemaVersion": 11, "activeId": null, "providers": []}`)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := sandbox(t)
			c.setup(t, h)
			p := filepath.Join(h, c.file)
			for _, id := range c.ids {
				if tg := targetByID(id); tg == nil || tg.Instructions != p {
					t.Fatalf("%s: %+v", id, tg)
				}
			}
			rowsOf := func() []AgentInstructions {
				t.Helper()
				v, err := ReadInstructions()
				if err != nil {
					t.Fatal(err)
				}
				var out []AgentInstructions
				for _, a := range v.Agents {
					if a.Path == p {
						out = append(out, a)
					}
				}
				if len(out) != 1 {
					t.Fatalf("%d rows for %s: %+v", len(out), p, out)
				}
				r := out[0]
				if got := slices.Sorted(slices.Values(append([]string{r.Agent}, r.Same...))); !slices.Equal(got, c.ids) {
					t.Fatalf("row's agents %v, want %v", got, c.ids)
				}
				if r.Name != c.row {
					t.Fatalf("row named %q, want %q", r.Name, c.row)
				}
				return out
			}
			written := func(res *Result) int {
				n := 0
				for _, id := range res.Changed {
					if slices.Contains(c.ids, id) {
						n++
					}
				}
				return n
			}
			shared := "Use tabs."
			ok(t)(SaveInstructions(InstructionsChange{Shared: &shared}))
			r := rowsOf()[0]
			if r.On {
				t.Fatalf("on before the switch: %+v", r)
			}
			want := blockBegin + "\nUse tabs.\n" + blockEnd + "\n"
			// the page switches the row's agent on
			res := ok(t)(SaveInstructions(InstructionsChange{Agents: []string{r.Agent}}))
			if s := read(t, p); s != want {
				t.Fatalf("after the switch:\n%q", s)
			}
			if n := written(res); n != 1 {
				t.Errorf("switched on, the file was written %d times: %v", n, res.Changed)
			}
			if r := rowsOf()[0]; !r.On || r.Edited {
				t.Fatalf("row after the switch: %+v", r)
			}
			// both on, as a list saved while they were two rows has them:
			// still one row, its agent the one whose part the file holds
			ok(t)(SaveInstructions(InstructionsChange{Agents: c.ids}))
			r = rowsOf()[0]
			if o := savedLib(t).instrOwner(targetByID(r.Agent), Targets()); !r.On || r.Agent != o || r.Edited {
				t.Fatalf("both on: row %+v, owner %q", r, o)
			}
			if s := read(t, p); s != want {
				t.Fatalf("both on:\n%q", s)
			}
			// the page switches the row off: its agent goes, and the
			// others with it, as they aren't rows of their own
			res = ok(t)(SaveInstructions(InstructionsChange{Agents: []string{}}))
			if s := read(t, p); s != "" {
				t.Fatalf("switched off:\n%q", s)
			}
			if n := written(res); n != 1 {
				t.Errorf("switched off, the file was written %d times: %v", n, res.Changed)
			}
			if r := rowsOf()[0]; r.On {
				t.Fatalf("row after the switch off: %+v", r)
			}
		})
	}
}

// savedLib is the library as saved.
func savedLib(t *testing.T) *Library {
	t.Helper()
	mu.Lock()
	defer mu.Unlock()
	lib, err := load()
	if err != nil {
		t.Fatal(err)
	}
	return lib
}
func TestIgnoreCachedComputerAgents(t *testing.T) {
	sandbox(t)
	data := `{"computers":[{"id":"mac","name":"Other Mac","at":"` + time.Now().UTC().Format(time.RFC3339) + `","agents":[{"id":"other-agent","name":"Other Agent","shape":{"instructions":"/other/AGENTS.md","skills":"/other/skills","mcp":"/other/mcp.json"}}]}]}`
	write(t, filepath.Join(settings.Dir(), "elsewhere.json"), data)
	lib, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range lib.Agents {
		if a.ID == "other-agent" {
			t.Error("cached agent offered in the Library")
		}
	}
	iv, err := ReadInstructions()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range iv.Agents {
		if a.Agent == "other-agent" {
			t.Error("cached agent offered on Instructions")
		}
	}
}

// 孙笑川 on Discord: the shared instructions were switched on for some
// agents, and the AGENTS.md they read was empty. Agents' files linked to
// one file (~/.claude/CLAUDE.md, ~/.codex/AGENTS.md and the rest linked to
// ~/.agents/AGENTS.md, as many keep them) are one file: the agent switched
// on writes its part there, and one switched off after it in the same sync
// took it out again. Through a link, a link to a file not made yet, a link
// to another agent's file and a hard link, the part stays, the links stay
// links, and the agents are one row.
func TestInstrLinkedFilesKeepThePartOn(t *testing.T) {
	type layout struct {
		name   string
		shared string   // the one file, under HOME
		links  []string // agents' files made links to it, under HOME
		hard   bool     // hard links instead
		made   bool     // the shared file is there before the first write
	}
	for _, c := range []layout{
		{name: "linked to ~/.agents/AGENTS.md", shared: ".agents/AGENTS.md", links: []string{".claude/CLAUDE.md", ".codex/AGENTS.md", ".gemini/GEMINI.md", ".config/opencode/AGENTS.md"}, made: true},
		{name: "linked to a file not made yet", shared: ".agents/AGENTS.md", links: []string{".claude/CLAUDE.md", ".codex/AGENTS.md", ".gemini/GEMINI.md", ".config/opencode/AGENTS.md"}},
		{name: "Codex's linked to Claude Code's", shared: ".claude/CLAUDE.md", links: []string{".codex/AGENTS.md", ".gemini/GEMINI.md"}, made: true},
		{name: "hard links", shared: ".agents/AGENTS.md", links: []string{".claude/CLAUDE.md", ".codex/AGENTS.md", ".gemini/GEMINI.md"}, hard: true, made: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := sandbox(t)
			for _, d := range []string{".claude", ".codex", ".gemini", ".config/opencode"} {
				if err := os.MkdirAll(filepath.Join(h, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			shared := filepath.Join(h, c.shared)
			if c.made {
				write(t, shared, "")
			} else if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
				t.Fatal(err)
			}
			for _, rel := range c.links {
				link := filepath.Join(h, rel)
				var err error
				if c.hard {
					err = os.Link(shared, link)
				} else {
					err = os.Symlink(shared, link)
				}
				if err != nil {
					t.Skipf("no link here: %v", err)
				}
			}
			isLinked := func() {
				t.Helper()
				if c.hard {
					return
				}
				for _, rel := range c.links {
					if st, err := os.Lstat(filepath.Join(h, rel)); err != nil || st.Mode()&os.ModeSymlink == 0 {
						t.Fatalf("%s is no longer a link: %v %v", rel, st, err)
					}
				}
			}
			text := "- 用简体中文回答\n- 先写测试"
			want := mpart(text)
			ok(t)(SaveInstructions(InstructionsChange{Texts: map[string]*string{defaultSet: &text}}))
			// Codex alone switched on, as the page does
			ok(t)(SaveInstructions(InstructionsChange{Agents: []string{"codex"}}))
			if s := read(t, shared); s != want {
				t.Fatalf("Codex switched on, its file holds %q", s)
			}
			isLinked()
			if res := ok(t)(Sync()); len(res.Problems) > 0 {
				t.Fatalf("sync: %+v", res.Problems)
			}
			if s := read(t, shared); s != want {
				t.Fatalf("after a sync, Codex's file holds %q", s)
			}
			// the page shows one row for the one file, on and not edited
			v, err := ReadInstructions()
			if err != nil {
				t.Fatal(err)
			}
			var row *AgentInstructions
			for i, a := range v.Agents {
				if a.Agent == "codex" || slices.Contains(a.Same, "codex") {
					row = &v.Agents[i]
				}
				if a.Agent == "claude" && !slices.Contains(a.Same, "codex") {
					t.Errorf("Claude Code is a row of its own: %+v", a)
				}
			}
			if row == nil || !row.On || row.Edited || row.Agent != "codex" {
				t.Fatalf("Codex's row: %+v", row)
			}
			// another switched on beside it: still the one part
			ok(t)(SaveInstructions(InstructionsChange{Agents: []string{"claude", "codex"}}))
			if s := read(t, shared); s != want {
				t.Fatalf("both on, the file holds %q", s)
			}
			// all switched off: the part goes, the links stay
			ok(t)(SaveInstructions(InstructionsChange{Agents: []string{}}))
			if s := read(t, shared); strings.Contains(s, blockBegin) {
				t.Fatalf("switched off, the file holds %q", s)
			}
			isLinked()
		})
	}
}
