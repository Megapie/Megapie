package cli

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestProviderRoutingPair(t *testing.T) {
	var p provider.Provider
	for in, want := range map[string]string{"rotate": provider.Rotate, "order": provider.Ordered, "smart": ""} {
		if err := applyPairs(&p, []string{"routing=" + in}); err != nil || p.Routing != want {
			t.Errorf("routing=%s: %q %v, want %q", in, p.Routing, err, want)
		}
	}
	p.Routing = provider.Rotate
	for _, bad := range []string{"fast", "fastest", "Speed", "speed-first", "manual", "cheapest", "expiring", "free-cheap", "fit"} {
		if err := applyPairs(&p, []string{"routing=" + bad}); err == nil || p.Routing != provider.Rotate {
			t.Errorf("routing=%s taken: %q", bad, p.Routing)
		}
	}
}
