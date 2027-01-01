package settings

import (
	"bytes"
	"os"
	"testing"
)

func TestRetiredSleepPreferences(t *testing.T) {
	dockHome(t)
	if err := os.WriteFile(Path(), []byte(`{"theme":"dark","keepAwake":true,"keepAwakeDisplay":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadChecked()
	if err != nil || s.Theme != "dark" {
		t.Fatalf("old preferences: theme=%q err=%v", s.Theme, err)
	}
	if err := Save(s); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(Path())
	if err != nil || bytes.Contains(b, []byte(`"keepAwake`)) || Load().Theme != "dark" {
		t.Fatalf("saved settings: %s %v", b, err)
	}
}
