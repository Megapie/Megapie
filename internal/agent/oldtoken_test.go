package agent

import (
	"testing"

	"github.com/yetone/magpie/internal/gateway"
)

// A key written under the old name still reaches the gateway, only for the
// agent it names, and never where the gateway asks for a key of its own.
func TestKeyUnderTheOldNameHolds(t *testing.T) {
	syncHome(t)
	for _, c := range []struct {
		v, want string
		holds   bool
	}{
		{"magpie", gateway.Token, true},
		{"magpie-grok", gateway.TokenFor("grok"), true},
		{"magpie-grok", gateway.TokenFor("pi"), false},
		{"magpie", gateway.TokenFor("grok"), false},
		{"magpie", "sk-magpie-abc", false},
		{"other", gateway.Token, false},
	} {
		if got := keyHolds(c.v, c.want); got != c.holds {
			t.Errorf("%s where %s was written: holds %v", c.v, c.want, got)
		}
	}
}
