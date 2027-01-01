package provider

import (
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

func TestPlansAvailableWithOldPreferences(t *testing.T) {
	signIn(t)
	t.Setenv("MAGPIE_NO_ACCOUNTS", "1")
	writeFile(t, settings.Path(), map[string]any{"noAccountDiscovery": true})
	for _, id := range []string{"codex", "copilot"} {
		if p, err := Find(id); err != nil || p.Account == nil {
			t.Errorf("signed-in %s account missing from Providers", id)
		}
	}
}
