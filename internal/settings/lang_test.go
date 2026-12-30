package settings

import (
	"os"
	"testing"
)

// MegaPie speaks English and Simplified Chinese. A settings.json or a backup
// from before may name a language it spoke then: Traditional Chinese reads
// the Chinese there is, the others English, the rest of the file stays, and
// none of them is taken anew.
func TestLanguagesNoLongerSpokenUpgrade(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	for was, want := range map[string]string{
		"zh-TW": "zh", "ja": "en", "de": "en", "ko": "en",
		"zh": "zh", "en": "en", "system": "system",
	} {
		raw := []byte(`{"theme":"dark","lang":"` + was + `"}`)
		var stored Settings
		if err := DecodeStored(raw, &stored); err != nil || stored.Lang != want {
			t.Errorf("a backup in %s reads %q, want %q (%v)", was, stored.Lang, want, err)
		}
		if err := os.WriteFile(Path(), raw, 0600); err != nil {
			t.Fatal(err)
		}
		s, err := LoadChecked()
		if err != nil || s.Lang != want || s.Theme != "dark" {
			t.Errorf("a file in %s reads %q, theme %q, want %q (%v)", was, s.Lang, s.Theme, want, err)
		}
		if err := Save(s); err != nil {
			t.Errorf("saving what a file in %s read: %v", was, err)
		}
		if got := Load(); got.Lang != want || got.Theme != "dark" {
			t.Errorf("saved again from %s: %q, theme %q", was, got.Lang, got.Theme)
		}
	}
	if Save(Settings{Lang: "ja"}) == nil {
		t.Error("a language MegaPie doesn't speak was saved")
	}
}
