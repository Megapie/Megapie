package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestClaudeCacheSet (Linka on Discord): Claude Code's prompt cache picked
// in its settings goes where the Usage card writes it, the user's other
// settings kept; Claude Code's default takes the key out; a value the card
// stashed is forgotten, so its Undo never puts an older one back over the
// pick; a variable Claude Code reads first leaves the file alone.
func TestClaudeCacheSet(t *testing.T) {
	home := claudeSettingsHome(t)
	path := filepath.Join(home, ".claude", "settings.json")
	flat := func() string { return strings.Join(strings.Fields(readClaudeFile(t, path)), "") }
	writeClaudeFile(t, path, `{"theme": "dark", "promptCacheTtl": "1h"}`)
	if s, _ := ClaudeCacheValue(home, ClaudeCache); s.Value != "1h" || s.Locked != "" {
		t.Fatalf("read %+v; want the user's own 1h", s)
	}
	if err := ClaudeCacheSet(home, ClaudeCache, "5m"); err != nil {
		t.Fatal(err)
	}
	if got := flat(); got != `{"theme":"dark","promptCacheTtl":"5m"}` {
		t.Fatalf("after 5m: %s", got)
	}
	if err := ClaudeCacheSet(home, ClaudeSubCache, "1h"); err != nil {
		t.Fatal(err)
	}
	if s, _ := ClaudeCacheValue(home, ClaudeSubCache); s.Value != "1h" {
		t.Fatalf("subagents %+v; want 1h", s)
	}
	for _, knob := range []string{ClaudeCache, ClaudeSubCache} {
		if err := ClaudeCacheSet(home, knob, ""); err != nil {
			t.Fatal(err)
		}
	}
	if got := flat(); got != `{"theme":"dark"}` {
		t.Fatalf("Claude Code's default left a key: %s", got)
	}
	if err := ClaudeCacheSet(home, ClaudeCache, ""); err != nil {
		t.Fatalf("default again: %v", err)
	}

	if err := ClaudeCacheSet(home, ClaudeCache, "1h"); err != nil {
		t.Fatal(err)
	}
	if got := flat(); got != `{"promptCacheTtl":"1h","theme":"dark"}` {
		t.Fatalf("after manual change: %s", got)
	}

	for _, bad := range [][2]string{{ClaudeCache, "2h"}, {"compact", "5m"}, {"cache", "5m"}} {
		if err := ClaudeCacheSet(home, bad[0], bad[1]); err == nil {
			t.Errorf("took %s=%q", bad[0], bad[1])
		}
	}

	// a variable Claude Code reads before the setting: nothing written
	writeClaudeFile(t, path, `{"env": {"CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL": "1h"}}`)
	if err := ClaudeCacheSet(home, ClaudeSubCache, "5m"); err == nil {
		t.Fatal("set under CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL")
	}
	if err := ClaudeCacheSet(home, ClaudeSubCache, ""); err == nil {
		t.Fatal("cleared under CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL")
	}
	t.Setenv("FORCE_PROMPT_CACHING_5M", "1")
	if err := ClaudeCacheSet(home, ClaudeCache, "1h"); err == nil {
		t.Fatal("set under FORCE_PROMPT_CACHING_5M")
	}
	if got := flat(); got != `{"env":{"CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL":"1h"}}` {
		t.Fatalf("wrote under a variable: %s", got)
	}
}

func claudeSettingsHome(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	for _, k := range []string{"CLAUDE_CODE_AUTO_COMPACT_WINDOW", "FORCE_PROMPT_CACHING_5M", "CLAUDE_CODE_PROMPT_CACHE_TTL", "CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL"} {
		t.Setenv(k, "")
	}
	return home
}

func writeClaudeFile(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readClaudeFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
