package cli

import "testing"

func TestModelContextCapIsGone(t *testing.T) {
	groupsHome(t)
	for _, cmd := range []string{"context-cap", "ctx-cap"} {
		if err := modelCmd([]string{cmd, "200k"}); err == nil {
			t.Errorf("accepted %s", cmd)
		}
	}
}
