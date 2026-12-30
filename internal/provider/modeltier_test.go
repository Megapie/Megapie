package provider

import (
	"testing"
)

func TestCleanModelTier(t *testing.T) {
	for in, want := range map[string]string{"": "", "usual": "", "Fast": "priority", "priority": "priority", "ultra": "ultrafast", " ultrafast ": "ultrafast"} {
		if got, err := CleanModelTier(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	if _, err := CleanModelTier("turbo"); err == nil {
		t.Error("turbo accepted")
	}
}
