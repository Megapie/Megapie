package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// With files under both names a rename touches neither. It said nothing was
// left under the old one, while the magpie setup sat there unused.
func TestDataRenameSaysBothFoldersHaveFiles(t *testing.T) {
	cliHome(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(os.Getenv("HOME"), ".config"))
	old := filepath.Dir(writeHomeFile(t, ".config/magpie/library.json", "{}\n"))
	now := filepath.Dir(writeHomeFile(t, ".config/megapie/settings.json", "{}\n"))
	before := homeFiles(t)
	out, err := printed(t, func() error { return run([]string{"data", "rename"}) })
	if err == nil || !strings.Contains(err.Error(), old) || !strings.Contains(err.Error(), now) || out != "" {
		t.Errorf("data rename: %v\n%s", err, out)
	}
	if d := filesChanged(before, homeFiles(t)); d != "" {
		t.Errorf("a folder was changed: %s", d)
	}
}

// Magpie deleted the conversations it recorded after a week. MegaPie doesn't,
// and nothing said that they are still there.
func TestDataRenameSaysRecordedConversationsStay(t *testing.T) {
	cliHome(t)
	config := filepath.Join(os.Getenv("HOME"), ".config")
	t.Setenv("XDG_CONFIG_HOME", config)
	writeHomeFile(t, ".config/magpie/settings.json", "{}\n")
	writeHomeFile(t, ".config/magpie/gateway-conversations/2026-12-01/c.json", "{}\n")
	out, err := printed(t, func() error { return run([]string{"data", "rename"}) })
	kept := filepath.Join(config, "megapie", "gateway-conversations")
	if err != nil || !strings.Contains(out, kept) {
		t.Errorf("data rename: %v, nothing of %s:\n%s", err, kept, out)
	}
	if _, err := os.Stat(filepath.Join(kept, "2026-12-01", "c.json")); err != nil {
		t.Error(err)
	}
}
