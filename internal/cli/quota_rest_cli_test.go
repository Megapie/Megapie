package cli

import "testing"

func TestObsoleteRestCommands(t *testing.T) {
	for _, cmd := range []string{"quota-rest", "limit-rest", "first-token", "retry-in-place"} {
		if err := providerCmd([]string{"provider", cmd, "xk", "60"}); err == nil {
			t.Errorf("accepted %s", cmd)
		}
	}
}
