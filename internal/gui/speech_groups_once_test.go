package gui

import (
	"fmt"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// manyRelays saves n relays that each list the same chat models and one
// text-to-speech model, as a user with many relays of one vendor's
// models has: magpie finds a group for each model they share, and the
// group of the speech model serves Settings › Models › Speech.
func manyRelays(t testing.TB, n, chat int) {
	var models []string
	for m := range chat {
		models = append(models, fmt.Sprintf("model-%d", m))
	}
	for i := range n {
		id := fmt.Sprintf("relay%d", i)
		if err := provider.Save(provider.Provider{ID: id, Name: fmt.Sprintf("Relay %d", i), Key: "k", Chat: "http://127.0.0.1:1/v1", Models: models}); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive(id, "http://127.0.0.1:1/v1", []catalog.Model{{ID: "tts-1", Serves: catalog.ServesSpeech}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.SaveGroup(provider.Group{ID: "voices", Name: "Voices", Members: []string{"relay0/tts-1", "relay1/tts-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{ID: "chat", Name: "Chat", Members: []string{"relay0/model-0", "relay1/model-0"}}); err != nil {
		t.Fatal(err)
	}
}

// BenchmarkSettingsStateManyGroups is a settings write's answer with 30
// relays of 200 models. On mote (M5 Pro, 18 cores, load 100 to 170 from
// other suites), 12-18: 3.10s an answer with audioRefs listing what serves
// each API once a group, 0.75s to 1.20s with it listed once a kind.
func BenchmarkSettingsStateManyGroups(b *testing.B) {
	h := b.TempDir()
	b.Setenv("HOME", h)
	b.Setenv("USERPROFILE", h)
	b.Setenv("XDG_CONFIG_HOME", h+"/.config")
	b.Setenv("XDG_CACHE_HOME", h+"/.cache")
	manyRelays(b, 30, 200)
	defer provider.Hold()()
	defer filememo.Hold()()
	for b.Loop() {
		// as a write leaves it: the catalog built again
		provider.Changed()
		settingsState()
	}
}

func TestSettingsStateKeepsModelEquivalences(t *testing.T) {
	sandboxHome(t)
	manyRelays(t, 6, 20)
	if err := catalog.SaveLive("relay0", "http://127.0.0.1:1/v1", []catalog.Model{
		{ID: "tts-1", Serves: catalog.ServesSpeech},
		{ID: "gpt-image-2", Draws: true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{ID: "drawers", Name: "Drawers", Members: []string{"relay0/gpt-image-2"}}); err != nil {
		t.Fatal(err)
	}
	defer provider.Hold()()
	defer filememo.Hold()()

	// Warm heldSettings before a save so we also verify Forget invalidates it.
	_ = settingsState()

	s := settings.Load()
	s.Theme = "dark"
	s.ModelSameAs = map[string]string{"relay0/model-0": "claude-sonnet-4-6"}
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}

	st := settingsState()
	if st.Theme != "dark" {
		t.Fatalf("Theme = %q, want dark", st.Theme)
	}
	if same, ok := catalog.UserSame("model-0"); !ok || same != "claude-sonnet-4-6" {
		t.Fatalf("catalog.UserSame(model-0) = (%q, %v), want (claude-sonnet-4-6, true)", same, ok)
	}
}

// BenchmarkSettingsStateAfterSave measures POST /api/settings (saving a theme
// change, leaving settings.json unsettled, followed by settingsState) with 30
// relays of 200 models.
func BenchmarkSettingsStateAfterSave(b *testing.B) {
	h := b.TempDir()
	b.Setenv("HOME", h)
	b.Setenv("USERPROFILE", h)
	b.Setenv("XDG_CONFIG_HOME", h+"/.config")
	b.Setenv("XDG_CACHE_HOME", h+"/.cache")
	manyRelays(b, 30, 200)
	{
		h1, h2 := provider.Hold(), filememo.Hold()
		_ = settingsState()
		h2()
		h1()
	}
	b.ResetTimer()
	i := 0
	for b.Loop() {
		h1, h2 := provider.Hold(), filememo.Hold()
		s := settings.Load()
		if i%2 == 0 {
			s.Theme = "dark"
		} else {
			s.Theme = "light"
		}
		i++
		if err := settings.Save(s); err != nil {
			b.Fatal(err)
		}
		_ = settingsState()
		h2()
		h1()
	}
}
