package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestLegacyRestCapDoesNotHoldDirectCodex(t *testing.T) {
	for _, capped := range []int{0, 30} {
		t.Run(itoa(capped), func(t *testing.T) {
			b := &spentBackend{refuse: codexSpent[0].refuse} // resets in 2h
			spentAccount(t, b, false)
			if capped > 0 {
				if err := provider.Save(provider.Provider{ID: "codex", LimitRestCap: capped}); err != nil {
					t.Fatal(err)
				}
			}
			rec := reviewOn(New(), oneAccountTurn, false)
			if rec.Code != 429 || b.n.Load() != 1 || !strings.Contains(rec.Body.String(), "usage_limit_reached") {
				t.Fatalf("got %d after %d calls: %s", rec.Code, b.n.Load(), rec.Body.String())
			}
			noneResting(t)
		})
	}
}
