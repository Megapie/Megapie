package agent

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewIsolatedFromHostAccounts(t *testing.T) {
	home, tmp := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("MAGPIE_NO_KEYCHAIN", "0")
	values := map[string]string{}
	for _, kv := range previewEnv(home, tmp) {
		k, v, _ := strings.Cut(kv, "=")
		values[k] = v
	}
	for k, want := range map[string]string{"HOME": tmp, "USERPROFILE": tmp, "CODEX_HOME": filepath.Join(tmp, ".codex"), "CLAUDE_CONFIG_DIR": "", "MAGPIE_NO_KEYCHAIN": "1"} {
		if values[k] != want {
			t.Errorf("%s not isolated", k)
		}
	}
}
