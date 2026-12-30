package all_test

import (
	"github.com/yetone/magpie/internal/pluginrt"
	_ "github.com/yetone/magpie/plugins/all"
	"testing"
)

func TestPrivateBuiltins(t *testing.T) {
	registered := map[string]bool{}
	for _, m := range pluginrt.Registered() {
		registered[m.ID] = true
	}
	for _, id := range []string{"middleware", "otel", "redact", "search", "skydive", "tools", "sessions", "budget", "rotation", "routing", "magpie-load"} {
		if registered[id] {
			t.Errorf("removed plugin %s remains available", id)
		}
	}
	for _, id := range []string{"gateway", "usage", "library", "groups", "warmups"} {
		if !registered[id] {
			t.Errorf("missing built-in %s", id)
		}
	}
}
