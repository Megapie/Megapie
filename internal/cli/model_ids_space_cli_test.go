package cli

import (
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestModelIDsKeepTheirSpace(t *testing.T) {
	var p provider.Provider
	if err := applyPairs(&p, []string{"models=Opus 5.5, gpt-5,Claude Opus 5.5"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"Opus 5.5", "gpt-5", "Claude Opus 5.5"}; !slices.Equal(p.Models, want) {
		t.Fatalf("models = %q, want %q", p.Models, want)
	}

	members := splitIDs("relay/Opus 5.5, b/vendor/m", nil)
	if want := []string{"relay/Opus 5.5", "b/vendor/m"}; !slices.Equal(members, want) {
		t.Fatalf("members = %q, want %q", members, want)
	}
}
