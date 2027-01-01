package library

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/pluginrt"
)

// outsides are changes made outside MegaPie that what an agent is given
// depends on: made sets each up, change does it, and has says whether the
// agent is up with it.
var outsides = []struct {
	name, section string
	made          func(t *testing.T) (change func(), has func() bool)
}{
	{"a set's own file is edited", "instructions", func(t *testing.T) (func(), func() bool) {
		h := sandbox(t)
		shared := filepath.Join(h, ".agents/AGENTS.md")
		write(t, shared, "Shared rules.\n")
		ok(t)(SaveInstructions(InstructionsChange{Agents: []string{"codex"}}))
		ok(t)(SaveInstructions(InstructionsChange{Create: &InstrSet{ID: "agents", Name: "Everyone", File: shared}}))
		return func() { write(t, shared, "Shared rules, edited by hand.\n") },
			func() bool { return strings.Contains(read(t, filepath.Join(h, ".codex/AGENTS.md")), "edited by hand") }
	}},
	{"Claude Desktop is put on MegaPie", "mcp", func(t *testing.T) (func(), func() bool) {
		h := sandbox(t)
		desktopFiles(t, h)
		if _, err := SaveServer("", Server{Name: "web", Transport: "http", URL: "https://example.com/mcp", Agents: []string{"claude-desktop"}}); err != nil {
			t.Fatal(err)
		}
		var profile string
		return func() { profile = desktopOnMagpie(t, h, `{"inferenceProvider": "gateway"}`) },
			func() bool { return slices.Contains(managedNames(managedOf(t, profile)), "web") }
	}},
	{"a project gets a worktree", "skills", func(t *testing.T) (func(), func() bool) {
		_, proj := projectLib(t)
		ok(t)(ProjectSkill(proj, "pdf", []string{"claude"}))
		wt := filepath.Join(filepath.Dir(proj), "app-fix")
		return func() {
				own := filepath.Join(proj, ".git", "worktrees", "app-fix")
				write(t, filepath.Join(own, "gitdir"), filepath.Join(wt, ".git")+"\n")
				write(t, filepath.Join(own, "commondir"), "../..\n")
				write(t, filepath.Join(wt, ".git"), "gitdir: "+own+"\n")
			}, func() bool {
				_, err := os.Stat(filepath.Join(wt, ".claude/skills/pdf/SKILL.md"))
				return err == nil
			}
	}},
}

// keepLinked runs KeepLinked, its rounds a few milliseconds apart, with the
// switches looked at as the gateway does, until the stop it returns.
func keepLinked(t *testing.T) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	var loops sync.WaitGroup
	loops.Go(func() { pluginrt.KeepFresh(ctx, func() time.Duration { return 5 * time.Millisecond }) })
	loops.Go(func() { KeepLinked(ctx, 5*time.Millisecond) })
	stop = sync.OnceFunc(func() { cancel(); loops.Wait() })
	t.Cleanup(stop)
	return stop
}

func gets(t *testing.T, has func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !has(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it never came about")
		}
	}
}

// What the user changes outside MegaPie reaches the agents with the next
// round, and only once it is open: with the Library or its section closed it
// is given to no agent, and the log says nothing of it.
func TestAgentsFollowWhatChangesOutside(t *testing.T) {
	for _, o := range outsides {
		t.Run(o.name, func(t *testing.T) {
			change, has := o.made(t)
			said, w := &bytes.Buffer{}, log.Writer()
			log.SetOutput(said)
			t.Cleanup(func() { log.SetOutput(w) })
			switches := func(yml string) { write(t, pluginrt.Path(), "plugins:\n  - id: library\n"+yml) }
			closed := func(what string) {
				t.Helper()
				time.Sleep(100 * time.Millisecond) // some twenty rounds
				if has() {
					t.Errorf("with %s closed the agent was given it", what)
				}
			}
			switches("    enabled: false\n")
			stop := keepLinked(t)
			change()
			closed("the Library")
			switches("    config: {disabled: " + o.section + "}\n")
			closed(o.section)
			switches("")
			gets(t, has)
			stop()
			if said.Len() > 0 {
				first, _, _ := strings.Cut(said.String(), "\n")
				t.Errorf("the log says %s", first)
			}
		})
	}
}

// What happened to an agent while no MegaPie ran, one installed anew, is put
// right as MegaPie starts.
func TestAgentsAreMadeRightAsMegaPieStarts(t *testing.T) {
	h := sandbox(t)
	text, rules := "Be brief.", filepath.Join(h, ".codex/AGENTS.md")
	ok(t)(SaveInstructions(InstructionsChange{Shared: &text, Agents: []string{"codex"}}))
	if err := os.Remove(rules); err != nil {
		t.Fatal(err)
	}
	keepLinked(t)
	gets(t, func() bool { return strings.Contains(readText(rules), text) })
}
