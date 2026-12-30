package catalog

import "testing"

func TestMagpieAddedUnderTheOldName(t *testing.T) {
	for d, want := range map[string]bool{"M via MegaPie": true, "M via magpie": true, "M": false} {
		if got := MagpieAdded("", "x/y", d); got != want {
			t.Errorf("%q: %v", d, got)
		}
	}
}
