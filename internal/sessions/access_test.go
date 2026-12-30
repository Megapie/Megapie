package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/settings"
)

// SetReads stood for the setting of which agents' sessions are read. No
// setting does now: the fixtures that call it only start afresh.
func SetReads(_ *bool, _ map[string]bool) error {
	Reset()
	return nil
}

// writeTwoAgents gives the home a Claude Code session and a Codex one,
// each with a call, and returns the Claude session's file.
func writeTwoAgents(t *testing.T, d callDirs) string {
	t.Helper()
	claude := filepath.Join(d.claude, "projects", "-work-app", "sess1.jsonl")
	writeLines(t, claude,
		`{"type":"user","timestamp":"`+stamp(0)+`","message":{"role":"user","content":"my secret plan"},"cwd":"/work/app","sessionId":"sess1"}`,
		claudeMsg("m1", "claude-opus-5-5", 100, 1, 0, 0, 1))
	name := "rollout-2026-09-20T10-00-00-0190aaaa-1111-7222-8333-444455556666.jsonl"
	lines := []string{`{"timestamp":"` + stamp(0) + `","type":"session_meta","payload":{"id":"thread-id","session_id":"sess-x","cwd":"/work/start"}}`}
	lines = append(lines, cxTurnLines(1, "t1", "gpt-6-astra", "high")...)
	lines = append(lines, tokenCountLine(2, cxUse(1000, 600, 0, 50, 20), cxUse(1000, 600, 0, 50, 20)), cxDoneLine(5, "t1", 5000, 700))
	writeLines(t, filepath.Join(d.codex, "sessions", "2026", "09", "20", name), lines...)
	return claude
}

func TestAgentHistoryStaysOff(t *testing.T) {
	d := setupCalls(t)
	writeTwoAgents(t, d)
	found := strings.Join(Found(), ",")
	if !strings.Contains(found, "claude") || !strings.Contains(found, "codex") {
		t.Errorf("Found() = %q, want claude and codex (found by their folders alone)", found)
	}

	check := func(when string) {
		t.Helper()
		if l := List(0); len(l) != 0 {
			t.Errorf("%s: List read %d sessions: %+v", when, len(l), l)
		}
		if _, ok := FindOne("claude", "sess1"); ok {
			t.Errorf("%s: found a Claude session despite history being off", when)
		}
		cs := Calls(time.Time{})
		if len(cs) != 2 {
			t.Errorf("%s: got %d local usage records, want Claude and Codex", when, len(cs))
		}
		for _, c := range cs {
			if _, err := ContentOf(c); err != ErrNotRead {
				t.Fatalf("%s: %s transcript access returned %v", when, c.Agent, err)
			}
			if c.ErrorText != "" || c.Cwd != "" || c.From != 0 {
				t.Errorf("%s: private information exposed by %s usage", when, c.Agent)
			}
		}
		if c := AgentCalls(time.Time{}, "codex"); len(c) != 1 || c[0].Agent != "codex" {
			t.Errorf("%s: missing Codex usage", when)
		}
		if s := CallSources(); len(s) != 2 {
			t.Errorf("%s: got %d usage sources, want two", when, len(s))
		}
		if st := StatsAt(0, callT0.Add(time.Hour)); len(st.Keys) != 0 {
			t.Errorf("%s: stats count %v", when, st.Keys)
		}
	}
	check("fresh install")
	writeLines(t, CachePath(), "{}")
	if err := os.MkdirAll(filepath.Join(filepath.Dir(CachePath()), "calls-v14"), 0o755); err != nil {
		t.Fatal(err)
	}
	Reset()
	check("existing caches")
	for _, grants := range []string{
		`{"sessionReads":{"asked":true,"agents":{"claude":true}}}`,
		`{"sessionReads":{"asked":true,"all":true}}`,
	} {
		writeLines(t, settings.Path(), grants)
		Reset()
		check(grants)
	}
}

func TestUsageOnlyCache(t *testing.T) {
	d := setupCalls(t)
	path := writeTwoAgents(t, d)
	reply := strings.Replace(claudeMsg("new", "claude-opus-5-5", 2, 4, 6, 8, 7), `"type":"text","text":"hi"`, `"type":"tool_use","input":{"secret":"private-tool"}`, 1)
	appendText(t, path, reply+"\n"+claudeSynthetic("private-error", 8, `,"isApiErrorMessage":true,"error":"private message"`)+"\n")
	for range 2 {
		cs := Calls(time.Time{})
		if len(cs) != 4 || cs[0].Error != "unknown" || cs[1].Output != 4 {
			t.Fatalf("missing local counts: %+v", cs)
		}
		b, err := os.ReadFile(callCachePath(path))
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"my secret plan", "private-tool", "private-error", "private message", "/work/app"} {
			if strings.Contains(string(b), secret) {
				t.Fatalf("usage cache contains %q", secret)
			}
		}
		Reset()
	}
	off := func() bool { return true }
	prev := OwnOff.Swap(&off)
	defer OwnOff.Store(prev)
	if len(Calls(time.Time{})) != 0 || len(CallSources()) != 0 {
		t.Error("gateway-only mode read local usage")
	}
}

func TestUsageOnlyCodexMetadata(t *testing.T) {
	d := setupCalls(t)
	writeTwoAgents(t, d)
	list := ListCallSources()
	if len(list.Identities) == 0 {
		t.Fatal("Codex identity missing")
	}
	if _, err := os.Stat(CachePath()); !os.IsNotExist(err) {
		t.Fatalf("usage generated a transcript index: %v", err)
	}
}
