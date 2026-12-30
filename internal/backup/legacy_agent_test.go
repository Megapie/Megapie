package backup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

func TestRestoreAgentPicksWithOldExclusions(t *testing.T) {
	setup := func(effort string) string {
		t.Helper()
		home(t)
		file := filepath.Join(os.Getenv("HOME"), ".codex", "config.toml")
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("model_reasoning_effort = \""+effort+"\"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(settings.Dir(), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settings.Path(), []byte(`{"agentsHere":["codex"],"lang":"zh","futureSetting":true}`), 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	setup("high")
	source, err := Collect(false, "test")
	if err != nil {
		t.Fatal(err)
	}
	if source.Agents["codex.effort"] != "high" {
		t.Fatal("Codex effort missing from backup")
	}
	data, err := Seal(source, "test passphrase")
	if err != nil {
		t.Fatal(err)
	}
	file := setup("low")
	bundle, err := Open(data, "test passphrase")
	if err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		raw, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(raw), want) {
			t.Fatalf("expected %s in restored Codex config, got %s (%v)", want, raw, err)
		}
	}
	if _, err := Restore(bundle, Parts{Settings: true}); err != nil {
		t.Fatal(err)
	}
	check("low")
	if _, err := Restore(bundle, Parts{Agents: true}); err != nil {
		t.Fatal(err)
	}
	check("high")
	if _, err := Restore(bundle, Parts{Settings: true, Agents: true}); err != nil {
		t.Fatal(err)
	}
	check("high")
}
