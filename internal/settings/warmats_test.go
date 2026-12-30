package settings

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// #1260 (Sinnhu): a daily warm-up has several times. A settings file from
// before them, with the one claudeWarmAt, has that one; the list is kept
// as 06:00, earliest first, once each, and its first written as
// claudeWarmAt for an older magpie.
func TestWarmAtsMigrate(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(), []byte(`{"claudeWarmAt":"6:00"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Load()
	if !slices.Equal(s.ClaudeWarmAts, []string{"06:00"}) || s.ClaudeWarmAt != "06:00" {
		t.Fatalf("old file: %q %q %q", s.ClaudeWarmAts, s.ClaudeWarmAt, s.ClaudeWarmAts)
	}
	if err := Save(s); err != nil {
		t.Fatal(err)
	}
	if s = Load(); !slices.Equal(s.ClaudeWarmAts, []string{"06:00"}) || s.ClaudeWarmAt != "06:00" {
		t.Fatalf("saved as read: %q %q", s.ClaudeWarmAts, s.ClaudeWarmAt)
	}
	// several, however given; the page still sends the first it was drawn with
	s.ClaudeWarmAts = []string{"19:10", " 9:00", "15:05:00", "09:00", ""}
	if err := Save(s); err != nil {
		t.Fatal(err)
	}
	if s = Load(); !slices.Equal(s.ClaudeWarmAts, []string{"09:00", "15:05", "19:10"}) || s.ClaudeWarmAt != "09:00" {
		t.Fatalf("several: %q %q", s.ClaudeWarmAts, s.ClaudeWarmAt)
	}
	// what an older magpie reads of the file: the day's first
	b, _ := os.ReadFile(Path())
	var old struct {
		ClaudeWarmAt string `json:"claudeWarmAt"`
	}
	if json.Unmarshal(b, &old) != nil || old.ClaudeWarmAt != "09:00" {
		t.Fatalf("first not kept for an older MegaPie:\n%s", b)
	}
	// one that isn't a time is refused, wherever it is in the list
	if Save(Settings{ClaudeWarmAts: []string{"09:00", "25:00"}}) == nil {
		t.Fatal("bad time in the list accepted")
	}
	// all removed, though the page still sends the first it was drawn with
	s.ClaudeWarmAts, s.ClaudeWarmAt = []string{}, "09:00"
	if err := Save(s); err != nil {
		t.Fatal(err)
	}
	if s = Load(); len(s.ClaudeWarmAts) != 0 || s.ClaudeWarmAt != "" {
		t.Fatalf("off: %q %q", s.ClaudeWarmAts, s.ClaudeWarmAt)
	}
}
