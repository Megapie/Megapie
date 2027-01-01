package cli

import "testing"

func TestAccountsDiscoveryRemoved(t *testing.T) {
	for _, mode := range []string{"off", "on"} {
		if err := run([]string{"accounts", "discovery", mode}); err == nil {
			t.Errorf("accepted retired discovery %s", mode)
		}
	}
}
