package library

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// onOS has magpie write and read the library as on os (cmdOS).
func onOS(t *testing.T, os string) {
	t.Helper()
	was := cmdOS
	cmdOS = os
	t.Cleanup(func() { cmdOS = was })
}

// TestSkillFolderBetweenSystems: a skill each computer has from its own
// folder keeps this computer's folder when the other's comes in: a link
// to it stays, a copy of it takes the files that came in. What this
// computer carries is the other's folder, so a sync doesn't go back and
// forth over it.
func TestSkillFolderBetweenSystems(t *testing.T) {
	for _, c := range []struct{ os, theirs string }{
		{"linux", `C:\Users\g\skills\notes`},
		{"windows", "/home/g/skills/notes"},
	} {
		for _, linked := range []bool{false, true} {
			t.Run(c.os+map[bool]string{false: "/copy", true: "/link"}[linked], func(t *testing.T) {
				onOS(t, c.os)
				h := sandbox(t)
				mine := filepath.Join(h, "myskills")
				skill(t, filepath.Join(mine, "notes"), "notes", "Mine")
				ok(t)(InstallSkills(mine, []string{"notes"}, []string{"claude"}))
				if !linked { // a copy, as where no link can be made
					if err := os.Remove(SkillPath("notes")); err != nil {
						t.Fatal(err)
					}
					if err := copyDir(filepath.Join(mine, "notes"), SkillPath("notes")); err != nil {
						t.Fatal(err)
					}
				}
				theirs := carry(t)
				theirs.Skills[0].Source = &Source{Kind: "folder", Dir: c.theirs}
				theirs.Skills[0].Files = map[string][]byte{"SKILL.md": []byte("---\nname: notes\ndescription: Theirs\n---\n")}
				theirs.Skills[0].Exec = nil
				sent := mustJSON(t, theirs.Skills)
				in := theirs
				ok(t)(Put(&in))

				if linksTo(SkillPath("notes"), filepath.Join(mine, "notes")) != linked {
					t.Errorf("linked to this computer's folder: %v, want %v", !linked, linked)
				}
				if s := read(t, filepath.Join(mine, "notes/SKILL.md")); !strings.Contains(s, "Mine") {
					t.Errorf("this computer's folder was written: %s", s)
				}
				want := "Theirs"
				if linked {
					want = "Mine"
				}
				if s := read(t, filepath.Join(SkillPath("notes"), "SKILL.md")); !strings.Contains(s, want) {
					t.Errorf("the library's notes: %s, want %s", s, want)
				}
				l, _ := load()
				if s := l.skill("notes"); s.Source.Dir != filepath.Join(mine, "notes") || s.Shared == nil || s.Shared.Dir != c.theirs {
					t.Errorf("notes: %+v %+v", s.Source, s.Shared)
				}
				if got := carry(t); got.Skills[0].Source.Dir != c.theirs || !linked && mustJSON(t, got.Skills) != sent {
					t.Errorf("carried\n%s\nnot what came in\n%s", mustJSON(t, got.Skills), sent)
				}
				again := theirs
				if r := ok(t)(Put(&again)); len(r.Changed) != 0 {
					t.Errorf("the same bundle again wrote %v", r.Changed)
				}
			})
		}
	}
}

// TestSkillFolderInOtherHome: a skill linked from a folder in another
// computer's home is linked from the same folder in this one's.
func TestSkillFolderInOtherHome(t *testing.T) {
	onOS(t, "linux")
	h := sandbox(t)
	skill(t, filepath.Join(h, "skills/pdf"), "pdf", "Here")
	b := Bundle{Skills: []*CarriedSkill{{Name: "pdf", Source: &Source{Kind: "folder", Dir: "/Users/magpie-test-other/skills/pdf"},
		Files: map[string][]byte{"SKILL.md": []byte("---\nname: pdf\ndescription: There\n---\n")}, Agents: []string{"claude"}}}}
	ok(t)(Put(&b))
	if to, err := os.Readlink(SkillPath("pdf")); err != nil || filepath.Clean(to) != filepath.Join(h, "skills/pdf") {
		t.Errorf("pdf: %q %v", to, err)
	}
	if got := carry(t); got.Skills[0].Source.Dir != "/Users/magpie-test-other/skills/pdf" {
		t.Errorf("carried %+v", got.Skills[0].Source)
	}
}

// TestBundleWithout: a bundle that leaves the skills or the servers out
// keeps this computer's, as JSON from another magpie says it.
func TestBundleWithout(t *testing.T) {
	h := sandbox(t)
	skill(t, filepath.Join(h, "src/pdf"), "pdf", "Read PDFs")
	ok(t)(InstallSkills(filepath.Join(h, "src"), []string{"pdf"}, []string{"claude"}))
	ok(t)(SaveServer("", Server{Name: "fs", Transport: "stdio", Command: "npx", Args: []string{"-y", "@mcp/fs"}, Agents: []string{"claude"}}))
	note := "From the other computer."
	ok(t)(SaveInstructions(InstructionsChange{Shared: &note, Agents: []string{"claude"}}))
	here := carry(t)

	var b Bundle
	if err := json.Unmarshal([]byte(`{"instructions":{"agents":["claude"]},"texts":{"default":"Theirs."},"mcp":[],"skills":[],"without":["mcp","skills"]}`), &b); err != nil {
		t.Fatal(err)
	}
	ok(t)(Put(&b))
	got := carry(t)
	if len(got.Skills) != 1 || len(got.MCP) != 1 || got.Texts["default"] != "Theirs." {
		t.Fatalf("after a bundle without skills and servers: %s", mustJSON(t, got))
	}
	if _, err := os.Stat(filepath.Join(h, ".claude/skills/pdf/SKILL.md")); err != nil {
		t.Errorf("pdf left claude: %v", err)
	}

	// Leaving one carries the other
	theirs := here
	theirs.MCP = []*Server{{Name: "web", Transport: "http", URL: "https://example.com/mcp", Agents: []string{"claude"}}}
	theirs.Skills = nil
	ok(t)(Put(theirs.Leaving(PartSkills)))
	got = carry(t)
	if len(got.Skills) != 1 || len(got.MCP) != 1 || got.MCP[0].Name != "web" {
		t.Fatalf("after one without skills: %s", mustJSON(t, got))
	}
	if l := here.Leaving(PartSkills, PartMCP); !slices.Equal(l.Without, []string{"mcp", "skills"}) || len(l.Skills) != 0 || len(l.MCP) != 0 || len(here.Skills) != 1 {
		t.Errorf("Leaving: %+v, and the bundle it was made from %d skills", l.Without, len(here.Skills))
	}
	if l := here.Leaving(); l != &here {
		t.Error("Leaving nothing made a copy")
	}
}

// A part turned back on joins by name, this computer's staying on a name
// both have.
func TestBundleJoined(t *testing.T) {
	mine := &Bundle{MCP: []*Server{{Name: "a", Command: "mine"}, {Name: "b", Command: "b"}},
		Skills: []*CarriedSkill{{Name: "x"}}, Icons: map[string]string{"a": "mine"}}
	theirs := &Bundle{MCP: []*Server{{Name: "a", Command: "theirs"}, {Name: "c", Command: "c"}},
		Skills: []*CarriedSkill{{Name: "y"}}, Icons: map[string]string{"a": "theirs", "c": "c"}}
	j := Joined(PartMCP, mine, theirs)
	var got []string
	for _, s := range j.MCP {
		got = append(got, s.Name+"="+s.Command)
	}
	if !slices.Equal(got, []string{"a=mine", "b=b", "c=c"}) || j.Icons["a"] != "mine" || j.Icons["c"] != "c" {
		t.Fatalf("servers joined: %v, icons %v", got, j.Icons)
	}
	if s := Joined(PartSkills, mine, theirs).Skills; len(s) != 2 || s[0].Name != "x" || s[1].Name != "y" {
		t.Fatalf("skills joined: %+v", s)
	}
	if Joined(PartMCP, mine, theirs.Leaving(PartMCP)) != nil || Joined(PartMCP, nil, theirs) != nil {
		t.Fatal("joined with a side that leaves the part out")
	}
}
