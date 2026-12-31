package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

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
