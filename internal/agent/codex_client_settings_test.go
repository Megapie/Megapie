package agent

import (
	"strings"
	"testing"
)

func TestCodexOwnsItsTaskModels(t *testing.T) {
	const prefs = `[memories]
extract_model = "fake/m1"
consolidation_model = "custom/model"
max_raw_memories_for_consolidation = 64
`
	home, read := codexHome(t, `{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`, "model = \"gpt-5.5\"\n\n"+prefs)
	cx := codex(home)
	for _, key := range []string{"compact_model", "memories"} {
		if cx.Field(key) != nil {
			t.Errorf("unexpected %s model control", key)
		}
	}
	for _, model := range []string{"fake/m1", "gpt-5.5"} {
		if err := cx.Field("model").Set(model); err != nil {
			t.Fatal(err)
		}
		if err := cx.Sync(); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(read(), prefs) {
			t.Errorf("native memory preferences changed on %s: %s", model, read())
		}
	}
}
