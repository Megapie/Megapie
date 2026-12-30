package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func putOrcaFile(t *testing.T, from, own, id, path string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	writeLines(t, path, strings.ReplaceAll(string(data), own, id))
}

func TestOrcaHomesFollowConsent(t *testing.T) {
	manageSetup(t)
	data := orcaUserData()
	const id = "019b1a2c-0000-7000-8000-0000000bc0e1"
	putOrcaFile(t, filepath.Join("testdata", "codex", "sessions", codexDay, codexOwn), mgCX, id,
		filepath.Join(data, "codex-accounts", "acct-1", "home", "sessions", codexDay, strings.Replace(codexOwn, mgCX, id, 1)))
	putOrcaFile(t, filepath.Join("testdata", "claude", "projects", "-work-app", mgCC+".jsonl"), mgCC, "bbbbbbbb-1111-4222-8333-0000000bc0e2",
		filepath.Join(data, "claude-profiles", "acct-1", "home", "projects", "-p", "bbbbbbbb-1111-4222-8333-0000000bc0e2.jsonl"))
	putOrcaFile(t, filepath.Join("testdata", "codex", "sessions", codexDay, codexOwn), mgCX, id,
		filepath.Join(data, "codex-runtime-home", "home", "sessions", codexDay, strings.Replace(codexOwn, mgCX, id, 1)))
	for _, on := range []bool{false, true} {
		if err := SetReads(new(bool), map[string]bool{"claude": on, "codex": on}); err != nil {
			t.Fatal(err)
		}
		if l := List(0); len(l) != 0 {
			t.Errorf("Orca with old permission %v: listed %d sessions", on, len(l))
		}
		if calls := Calls(time.Time{}); len(calls) != 8 || len(callsOf(calls, "codex")) == 0 || len(callsOf(calls, "claude")) == 0 {
			t.Errorf("Orca with old permission %v: counted %d calls", on, len(calls))
		}
		if _, ok := FindOne("claude", "bbbbbbbb-1111-4222-8333-0000000bc0e2"); ok {
			t.Error("FindOne read Orca's Claude Code folder")
		}
		if _, ok := FindOne("codex", id); ok {
			t.Error("FindOne read Orca's Codex folder")
		}
	}
}

// Orca's mirror home holds a hard link of every rollout the user has: it
// is told from Orca's own by the listing alone (name, size and time), so
// a poll reads none of them to find out. One that differs, or that only
// shares a name, is Orca's, left to distinctCodexFiles.
func TestOrcaCopiesFromTheListing(t *testing.T) {
	own := filepath.Join("codex", "sessions", codexDay, codexOwn)
	other := filepath.Join("codex", "sessions", codexDay, "rollout-2026-09-20T16-00-00-019b1a2c-0000-7000-8000-000000000001.jsonl")
	lists := [][]file{{{path: own, size: 100, mod: 5}, {path: other, size: 7, mod: 9}}}
	mirror := filepath.Join("orca", "codex-runtime-home", "home", "sessions", codexDay)
	fs := []file{
		{path: filepath.Join(mirror, codexOwn), size: 100, mod: 5},                               // the hard link
		{path: filepath.Join(mirror, filepath.Base(other)), size: 8, mod: 9},                     // grown since: Orca's to tell
		{path: filepath.Join(mirror, "rollout-2026-09-20T17-00-00-orca.jsonl"), size: 1, mod: 1}, // Orca's alone
	}
	got := orcaCopies(fs, lists)
	if len(got) != 2 || got[0].path != fs[1].path || got[1].path != fs[2].path {
		t.Errorf("orcaCopies = %+v, want the two that are not the user's", got)
	}
	if got := orcaCopies(fs, nil); len(got) != 3 {
		t.Errorf("with nothing of the user's listed, orcaCopies dropped %d", 3-len(got))
	}
}
