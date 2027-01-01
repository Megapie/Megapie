package agent

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/legacy"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// Agents set up under the old name keep it until the user asks for the move;
// then each one's config names megapie, on the same model, with nothing of
// the old provider left.
func TestAgentsMoveOffTheOldName(t *testing.T) {
	t.Run("picked", func(t *testing.T) { moveOffTheOldName(t, false) })
	t.Run("connected", func(t *testing.T) { moveOffTheOldName(t, true) })
}

func moveOffTheOldName(t *testing.T, connect bool) {
	home := syncHome(t)
	if err := provider.Save(provider.Provider{ID: "p", Name: "P", Key: "k", Chat: "http://127.0.0.1:1/v1", Responses: "http://127.0.0.1:1/v1", Models: []string{"m"}}); err != nil {
		t.Fatal(err)
	}
	back := useID(legacy.Agents)
	was := map[string]map[string]string{}
	for _, a := range All() {
		if a.Path == "" || !strings.HasPrefix(a.Path, home) || len(a.Fields) == 0 {
			continue
		}
		f := a.Fields[0]
		for _, o := range f.Options(a.Values()) {
			if strings.HasPrefix(o.Value, "magpie/") {
				os.MkdirAll(filepath.Dir(a.Path), 0o755)
				var err error
				if connect {
					err = a.Connect()
				}
				if err == nil {
					err = a.Apply(f.Key, o.Value)
				}
				if err != nil {
					t.Logf("%s: not set up: %v", a.ID, err)
				} else {
					was[a.ID] = a.Values()
				}
				break
			}
		}
	}
	back()
	if len(was) < 15 {
		t.Fatalf("only %d agents set up: %v", len(was), slices.Sorted(maps.Keys(was)))
	}

	if !NamesDue() {
		t.Fatal("nothing is due with every agent under the old name")
	}
	restore := magpieID
	if m, _, w := StartNames(); len(m)+len(w) != 0 || magpieID != legacy.Agents {
		t.Fatalf("before the user asked: moved %v, left %v, known by %s", m, w, magpieID)
	}
	for _, a := range All() {
		if v := was[a.ID]; v != nil && !maps.Equal(a.Values(), v) {
			t.Errorf("%s reads %v before the move, was %v", a.ID, a.Values(), v)
		}
	}
	useID(restore)

	TakeNames()
	_, _, waiting := StartNames()
	if len(waiting) > 0 || NamesDue() {
		t.Fatalf("left on the old name: %v (due %v)", waiting, NamesDue())
	}
	for _, a := range All() {
		v := was[a.ID]
		if v == nil {
			continue
		}
		want := maps.Clone(v)
		if a.ID != "codex" {
			newValues(want)
		}
		if got := a.Values(); !maps.Equal(got, want) {
			t.Errorf("%s is on %v, want %v", a.ID, got, want)
		}
	}
	old := regexp.MustCompile(`.*\bmagpie\b.*`)
	filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(p, filepath.Join(home, ".config", "megapie")) {
			return nil
		}
		if strings.Contains(filepath.Base(p), "magpie") {
			t.Errorf("%s is left", p)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Error(err)
		}
		for _, l := range old.FindAllString(strings.ReplaceAll(string(b), home, "~"), 4) {
			t.Errorf("%s: %.200s", strings.TrimPrefix(p, home), strings.TrimSpace(l))
		}
		return nil
	})
}

// TestNamesMoveStart is a start of its own for the tests below: ended, or
// held until its input ends, once it says MAGPIE_NAMES_AT.
func TestNamesMoveStart(t *testing.T) {
	if os.Getenv("MAGPIE_NAMES_MOVE") == "" {
		t.Skip("run by the tests of a move")
	}
	if at := os.Getenv("MAGPIE_NAMES_AT"); at != "" {
		log.SetOutput(sayAt(at))
	}
	StartNames()
}

type sayAt string

func (at sayAt) Write(p []byte) (int, error) {
	if strings.Contains(string(p), string(at)) {
		os.Stdout.WriteString("\nthere\n")
		io.Copy(io.Discard, os.Stdin)
	}
	return len(p), nil
}

// startNames starts one, and waits until it says at. It goes on once in is
// closed.
func startNames(t *testing.T, at string) (start *exec.Cmd, in io.Closer) {
	t.Helper()
	start = exec.Command(os.Args[0], "-test.run=^TestNamesMoveStart$", "-test.count=1")
	start.Env = append(os.Environ(), "MAGPIE_NAMES_MOVE=1", "MAGPIE_NAMES_AT="+at)
	in, err := start.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := start.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := start.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { start.Process.Kill(); start.Wait() })
	if at != "" {
		for lines := bufio.NewScanner(out); lines.Text() != "there"; {
			if !lines.Scan() {
				t.Fatalf("the start never said %q", at)
			}
		}
	}
	return start, in
}

const ownStepCode = "defaultProvider = \"mine\"\ndefaultModel = \"own\"\n"

// onOldNames is a home with the agents on magpie, each with settings of the
// user's own to go back to, and asked to be moved. Of OpenCode's the user
// picked the small model once it was on magpie.
func onOldNames(t *testing.T, ids ...string) (home string) {
	t.Helper()
	home = syncHome(t)
	if err := provider.Save(provider.Provider{ID: "p", Name: "P", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m"}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, openCodeIn(home), `{"model":"anthropic/claude-sonnet-4-5"}`)
	writeFile(t, stepCodeIn(home), ownStepCode)
	defer useID(legacy.Agents)()
	for _, id := range ids {
		a, err := Find(id)
		if err == nil {
			err = a.Connect()
		}
		if err == nil {
			err = a.Apply("model", "magpie/p/m")
		}
		if err != nil {
			t.Fatal(id, err)
		}
	}
	if err := edit.SetJSON(openCodeIn(home), edit.KV{Path: "small_model", Value: "anthropic/claude-haiku-4-5"}); err != nil {
		t.Fatal(err)
	}
	TakeNames()
	return home
}

func openCodeIn(home string) string {
	return filepath.Join(home, ".config", "opencode", "opencode.json")
}
func stepCodeIn(home string) string { return filepath.Join(home, ".stepcode", "config.toml") }

// areMoved checks that the agents are on MegaPie's name, on the model they
// were on, and that a Disconnect leaves what the user had.
func areMoved(t *testing.T, home string, ids ...string) {
	t.Helper()
	for _, id := range ids {
		a, err := Find(id)
		if err != nil {
			t.Fatal(err)
		}
		if got := a.Values()["model"]; got != "megapie/p/m" {
			t.Errorf("%s is on %q once moved, want megapie/p/m", a.Name, got)
		}
		if err := a.Disconnect(); err != nil {
			t.Errorf("%s: %v", a.Name, err)
		}
	}
	var got map[string]any
	json.Unmarshal([]byte(readFile(openCodeIn(home))), &got)
	if p, _ := got["provider"].(map[string]any); got["model"] != "anthropic/claude-sonnet-4-5" || got["small_model"] != "anthropic/claude-haiku-4-5" || len(p) != 0 {
		t.Errorf("OpenCode disconnected isn't on the user's own models, and those alone: %v", got)
	}
	if got := readFile(stepCodeIn(home)); got != ownStepCode {
		t.Errorf("StepCode disconnected has %q, want the user's own %q", got, ownStepCode)
	}
}

// A start ended the moment an agent's config is off the old name, or on the
// new one with that not noted yet, leaves the next one to finish: the agent
// is on the model it was on, and a Disconnect gives back what was the
// user's.
func TestNamesMoveGoesOnAfterAKill(t *testing.T) {
	t.Run("off the old name", func(t *testing.T) {
		home := onOldNames(t, "opencode")
		start, _ := startNames(t, "")
		for end := time.Now().Add(30 * time.Second); strings.Contains(readFile(openCodeIn(home)), "magpie/"); {
			if time.Now().After(end) {
				t.Fatal("the start never took OpenCode off the old name")
			}
		}
		start.Process.Kill()
		start.Wait()
		StartNames()
		areMoved(t, home, "opencode")
	})
	for _, id := range []string{"opencode", "stepcode"} {
		t.Run(id+" on the new", func(t *testing.T) {
			home := onOldNames(t, id)
			start, _ := startNames(t, "names megapie now")
			start.Process.Kill()
			start.Wait()
			StartNames()
			areMoved(t, home, id)
		})
	}
}

// Two starts at once, as an agent's `megapie mcp hub` beside the app: the
// second leaves the agents to the first.
func TestNamesMovedByOneStartOnly(t *testing.T) {
	home := onOldNames(t, "opencode", "stepcode")
	first, in := startNames(t, "names megapie now")
	defer provider.Hold()()
	done := make(chan struct{})
	go func() { StartNames(); close(done) }()
	select {
	case <-done:
		t.Error("the second start didn't wait for the first")
	case <-time.After(300 * time.Millisecond):
	}
	in.Close()
	if err := first.Wait(); err != nil {
		t.Fatal(err)
	}
	<-done
	areMoved(t, home, "opencode", "stepcode")
}

// What two MegaPies set on their agents at once is all recorded.
func TestRecordsOfTwoProcessesAreAllKept(t *testing.T) {
	const n = 40
	set := func(id string) {
		for i := range n {
			record(id, fmt.Sprint("field", i), "megapie/m")
		}
	}
	if os.Getenv("MAGPIE_TEST_OTHER_RECORDS") != "" {
		set("other")
		return
	}
	syncHome(t)
	other := exec.Command(os.Args[0], "-test.run=^TestRecordsOfTwoProcessesAreAllKept$")
	other.Env = append(os.Environ(), "MAGPIE_TEST_OTHER_RECORDS=1")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(30 * time.Second); appliedOf("other").Fields == nil && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	set("mine")
	if err := other.Wait(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"mine", "other"} {
		if got := len(appliedOf(id).Fields); got != n {
			t.Errorf("%d of the %d fields set on %s are recorded", got, n, id)
		}
	}
}

// The Code tab's folder of the Claude Desktop MegaPie runs keeps its MCP
// servers' sign-ins as it is renamed: Claude Code on a Mac keeps them in the
// keychain, in an item it names for the folder's path.
func TestDesktopFolderKeepsItsKeychainItem(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("only a Mac has the folder")
	}
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("USER", "tester")
	bin, store := t.TempDir(), t.TempDir()
	testenv.Program(t, filepath.Join(bin, "security"), `#!/bin/sh
[ "$1" = -i ] && { read -r l; eval "set -- $l"; }
cmd=$1; shift; s=; w=
while [ $# -gt 0 ]; do case "$1" in -s) s=$2; shift;; -a) shift;; -w) [ $# -gt 1 ] && { w=$2; shift; };; esac; shift; done
f="`+store+`/$s"
case $cmd in
find-generic-password) [ -f "$f" ] || exit 44; cat "$f";;
add-generic-password) printf %s "$w" > "$f";;
delete-generic-password) rm "$f";;
esac
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	item := func(name string) string {
		sum := sha256.Sum256([]byte(filepath.Join(home, name)))
		return filepath.Join(store, "Claude Code-credentials-"+hex.EncodeToString(sum[:])[:8])
	}
	const signIns = `{"mcpOAuth":{"docs":{"accessToken":"t"}}}`
	writeFile(t, filepath.Join(home, ".claude-magpie-desktop", ".claude.json"), "{}")
	writeFile(t, item(".claude-magpie-desktop"), signIns)

	moveDesktopFolders()
	if _, err := os.Stat(filepath.Join(home, ".claude-megapie-desktop", ".claude.json")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(item(".claude-megapie-desktop")); string(got) != signIns {
		t.Errorf("its item has %q", got)
	}
	if _, err := os.Stat(item(".claude-magpie-desktop")); err == nil {
		t.Error("the old item is left")
	}
}
