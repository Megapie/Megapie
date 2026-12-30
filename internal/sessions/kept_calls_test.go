package sessions

import (
	"path/filepath"

	"testing"
	"time"
)

// spentBy is what one agent's calls since the start come to, as Usage reads
// them: how many, and their tokens.
type spentOf struct{ calls, tokens int }

func spentBy(agent string) spentOf {
	var s spentOf
	for _, c := range Calls(time.Time{}) {
		if c.Agent == agent {
			s.calls++
			s.tokens += c.Input + c.Output + c.CacheRead + c.CacheWrite + c.Reasoning
		}
	}
	return s
}

// keptFilesOf are the month files of agent's kept calls.
func keptFilesOf(t *testing.T, agent string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(keptCallsDir(), agent, "*.json"))
	return m
}

// Two calls alike (no message or response id, the same session, time,
// model and tokens) are two calls, and keeping them again keeps no more.
func TestKeptCallsAlikeBothCount(t *testing.T) {
	manageSetup(t)
	at := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	c := Call{Time: at, Agent: "codex", Session: "s", Model: "m", Tokens: Tokens{Input: 10, Output: 1}}
	for range 2 {
		if _, err := keepCallNumbers([]Call{c, c}, ""); err != nil {
			t.Fatal(err)
		}
		if n := len(keptCallsOf(time.Time{}, "codex")); n != 2 {
			t.Fatalf("%d kept, want 2", n)
		}
	}
}
