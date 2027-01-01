package cli

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestProviderRejectsErrorRouting(t *testing.T) {
	p := provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "https://x/v1"}
	for _, v := range []string{"pass", "magpie", "pass-through", "default"} {
		if err := applyPairs(&p, []string{"errors=" + v}); err == nil || p.PassErrors {
			t.Errorf("accepted errors=%s: %v", v, err)
		}
	}
	p.PassErrors = true
	if err := applyPairs(&p, []string{"errors=loud"}); err == nil || !p.PassErrors {
		t.Fatalf("errors=loud taken: %v", err)
	}
	a := provider.Provider{ID: "codex", Name: "Codex", Account: &provider.Account{}, Chat: "https://x/v1"}
	if err := applyPairs(&a, []string{"errors=pass"}); err == nil || a.PassErrors {
		t.Fatalf("an account took errors=pass: %v", err)
	}
}
