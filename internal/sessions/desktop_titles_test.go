package sessions

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDesktopSessionTitleIdentity(t *testing.T) {
	setup(t)
	data, threep := t.TempDir(), t.TempDir()
	old := callDesktopDirs
	callDesktopDirs = func() []string { return []string{data, threep} }
	held := desktopTitlesHeld
	desktopTitlesHeld = 0
	t.Cleanup(func() { callDesktopDirs, desktopTitlesHeld = old, held; Reset() })
	for i, root := range []string{data, threep} {
		name := []string{"Original", "Fork"}[i]
		writeDesktopTitle(t, filepath.Join(root, "claude-code-sessions", "account", "org", "local_session.json"), `{"sessionId":"local_session","cliSessionId":"shared","title":"`+name+`","priorCliSessionIds":["old"],"forkedFromSessionId":"local_parent"}`)
	}
	if got := Titles([]string{"claude-desktop:shared", "claude-desktop:old", "claude-desktop:local_parent"}); len(got) != 0 {
		t.Fatalf("ambiguous or fork-parent IDs were named: %v", got)
	}
	// An explicit current CLI ID takes precedence over another session's old ID.
	writeDesktopTitle(t, filepath.Join(threep, "claude-code-sessions", "account", "org", "local_session.json"), `{"cliSessionId":"old","title":"Current owner"}`)
	if got := Titles([]string{"claude-desktop:old"})["claude-desktop:old"]; got != "Current owner" {
		t.Fatalf("prior ID overrode its current owner: %q", got)
	}
	writeDesktopTitle(t, filepath.Join(threep, "claude-code-sessions", "account", "org", "local_session.json"), `{"cliSessionId":"old","title":""}`)
	if got := Titles([]string{"claude-desktop:old"})["claude-desktop:old"]; got != "" {
		t.Fatalf("an unnamed current owner inherited another session's prior title: %q", got)
	}
}

// Desktop's other handles name the session too, as Desktop's own
// LocalSessionManager counts them: unarchivedCliSessionId is live like
// cliSessionId, preClearCliSessionId is lineage like priorCliSessionIds, and
// a record with no cliSessionId runs under its sessionId without "local_".
func TestDesktopSessionTitleHandles(t *testing.T) {
	setup(t)
	data := t.TempDir()
	old, held := callDesktopDirs, desktopTitlesHeld
	callDesktopDirs, desktopTitlesHeld = func() []string { return []string{data} }, 0
	t.Cleanup(func() { callDesktopDirs, desktopTitlesHeld = old, held; Reset() })
	dir := filepath.Join(data, "claude-code-sessions", "account", "org")
	writeDesktopTitle(t, filepath.Join(dir, "local_a.json"), `{"sessionId":"local_a","cliSessionId":"a-live","unarchivedCliSessionId":"a-unarchived","preClearCliSessionId":"a-cleared","title":"Handles"}`)
	writeDesktopTitle(t, filepath.Join(dir, "local_b0000000-0000-4000-8000-000000000000.json"), `{"sessionId":"local_b0000000-0000-4000-8000-000000000000","title":"No CLI id yet"}`)
	want := map[string]string{"a-live": "Handles", "a-unarchived": "Handles", "a-cleared": "Handles", "a": "Handles",
		"b0000000-0000-4000-8000-000000000000": "No CLI id yet"}
	ids := []string{"a-live", "a-unarchived", "a-cleared", "a", "b0000000-0000-4000-8000-000000000000", "local_a"}
	if got := DesktopTitles(ids); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// A list of many native Desktop sessions looks at Desktop's metadata files
// once, not once per session: assemble asks for each session's name.
func TestDesktopTitlesReadOncePerList(t *testing.T) {
	setup(t)
	data := t.TempDir()
	old, held := callDesktopDirs, desktopTitlesHeld
	callDesktopDirs, desktopTitlesHeld = func() []string { return []string{data} }, time.Minute
	t.Cleanup(func() { callDesktopDirs, desktopTitlesHeld = old, held; Reset() })
	const n = 12
	for i := range n {
		id := fmt.Sprintf("cccccccc-0000-4000-8000-%012d", i)
		home := filepath.Join(data, "local-agent-mode-sessions", "account", "org", fmt.Sprintf("local_%d", i))
		writeDesktopTitle(t, home+".json", fmt.Sprintf(`{"sessionId":"local_%d","cliSessionId":"%s","title":"Cowork %d"}`, i, id, i))
		writeDesktopTitle(t, filepath.Join(home, ".claude", "projects", "-work", id+".jsonl"),
			`{"parentUuid":null,"isSidechain":false,"type":"user","message":{"role":"user","content":"hi"},"uuid":"u","timestamp":"2026-09-20T10:00:00.000Z","cwd":"/work","sessionId":"`+id+`"}`+"\n")
	}
	Reset()
	desktopTitles.Lock()
	before := desktopTitles.scans
	desktopTitles.Unlock()
	named := 0
	for _, s := range List(All) {
		if s.Agent == "claude-desktop" && strings.HasPrefix(s.Title, "Cowork ") {
			named++
		}
	}
	desktopTitles.Lock()
	scans := desktopTitles.scans - before
	desktopTitles.Unlock()
	if named != n || scans != 1 {
		t.Fatalf("%d of %d sessions named, metadata looked at %d times, want once", named, n, scans)
	}
}

func writeDesktopTitle(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
