package sessions

import (
	"errors"

	"os"
	"path/filepath"

	"strings"
	"testing"
)

// cryingLiu on X (Windows 11, Codex, the sessions MCP server): five ways
// a search or a read with find missed what the session holds.

// 4. An agent is its id or its name, in any case; one not known says
// which are here.
func TestAgentOf(t *testing.T) {
	was := AgentNames
	t.Cleanup(func() { AgentNames = was })
	AgentNames = func() map[string][]string {
		return map[string][]string{"codex": {"Codex", "Codex"}, "claude": {"Claude Code", "Claude Code"}, "cursor-agent": {"Cursor", "Cursor CLI"}}
	}
	codex := t.TempDir()
	t.Setenv("CODEX_HOME", codex)
	claude := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	for _, d := range []string{filepath.Join(codex, "sessions"), filepath.Join(claude, "projects")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for typed, want := range map[string]string{
		"": "", "codex": "codex", "Codex": "codex", " CODEX ": "codex", "claude": "claude",
		"claude code": "claude", "Claude-Code": "claude", "cursor cli": "cursor-agent",
	} {
		if got, err := AgentOf(typed); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", typed, got, err, want)
		}
	}
	_, err := AgentOf("Codx")
	if !errors.Is(err, ErrUnknownAgent) || !strings.Contains(err.Error(), "claude (Claude Code), codex") {
		t.Fatalf("unknown: %v", err)
	}
}
