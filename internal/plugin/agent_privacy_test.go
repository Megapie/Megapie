package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRetiredPluginsKeepStandaloneLaunchersOutOfHost(t *testing.T) {
	for _, pkg := range []string{`{"magpie":{"privacyModels":{"command":"unused"}}}`, `{"magpie":{"privacyRules":{"command":"unused"}}}`} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(pkg), 0600); err != nil {
			t.Fatal(err)
		}
		if !InMagpieOnly(dir) || !unsupported(dir) {
			t.Errorf("accepted retired plugin %s", pkg)
		}
	}
}
