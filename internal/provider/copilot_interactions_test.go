package provider

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestCopilotInteractionsScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c CopilotInteractions
		eligible := func(id, model string) bool {
			p := Provider{ID: id, Account: &Account{Agent: "copilot", interactions: func(context.Context, string) bool { return true }}}
			return c.Serves(t.Context(), p, model, model)
		}
		if !eligible("a", "one") || !c.UseChat("a", "one", 422, nil) || eligible("a", "one") || !eligible("b", "one") || !eligible("a", "two") {
			t.Fatal("a refusal must apply only to the same provider and model")
		}
		time.Sleep(5 * time.Minute)
		if !eligible("a", "one") {
			t.Fatal("request refusal survived its five minutes")
		}
		c.UseChat("a", "one", 404, nil)
		c.UseChat("a", "one", 400, nil)
		time.Sleep(time.Hour)
		if eligible("a", "one") {
			t.Fatal("an unsupported endpoint was selected again")
		}
	})
}
