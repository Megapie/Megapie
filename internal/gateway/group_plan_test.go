package gateway

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// planTrio saves three keys, one model each, for a group editor's preview
// to plan over.
func planTrio(t *testing.T) {
	t.Helper()
	fresh(t)
	for _, id := range []string{"pa", "pb", "pc"} {
		if err := provider.Save(provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k-" + id, Chat: "http://127.0.0.1:1/v1", Models: []string{"m"}}); err != nil {
			t.Fatal(err)
		}
	}
}

func planOrder(p GroupPlan) string {
	var ids []string
	for _, r := range p.Rows {
		ids = append(ids, r.Provider)
	}
	return strings.Join(ids, " ")
}

// Cheapest first shows each member's price, the cheapest first.
func TestGroupPlanCheapest(t *testing.T) {
	planTrio(t)
	f := func(v float64) *float64 { return &v }
	if err := settings.Save(settings.Settings{ModelPrices: map[string]settings.ModelPrice{
		"pa/m": {Input: f(3), Output: f(15), CacheRead: f(0.3), CacheWrite: f(0)},
		"pb/m": {Input: f(0.5), Output: f(1), CacheRead: f(0.05), CacheWrite: f(0)},
		"pc/m": {Input: f(1), Output: f(4), CacheRead: f(0.1), CacheWrite: f(0)},
	}}); err != nil {
		t.Fatal(err)
	}
	got := PlanGroup(provider.Group{ID: "cheap", Members: []string{"pa/m", "pb/m", "pc/m"}, Routing: provider.Cheapest})
	if planOrder(got) != "pb pc pa" {
		t.Fatalf("cheapest: %q", planOrder(got))
	}
	if p := got.Rows[0].Price; p == nil || p.Input != 0.5 || p.Output != 1 {
		t.Fatalf("price: %+v", got.Rows[0].Price)
	}
	if slices.ContainsFunc(got.Rows, func(r PlanRow) bool { return r.Price == nil }) {
		t.Fatalf("a row without its price: %+v", got.Rows)
	}
}

// Cheapest first's preview scales each member by its provider's active
// rate window (enocxzlw on X: Qwen Token Plan at ×100), both on a
// provider weighed with the group and on one keeping its own routing
// (or a nested group).
func TestGroupPlanCheapestFollowsRateWindows(t *testing.T) {
	fresh(t)
	f := func(v float64) *float64 { return &v }
	for _, p := range []provider.Provider{
		{ID: "deepseek", Name: "DeepSeek", Key: "sk-ds", Chat: "https://api.deepseek.com/v1", Models: []string{"deepseek-v4.1-flash"}},
		{ID: "openrouter", Name: "OpenRouter", Key: "sk-or", Chat: "https://openrouter.ai/api/v1", Models: []string{"deepseek/deepseek-v4.1-flash-1214"}},
		{ID: "qwen-token-plan", Preset: "qwen-token-plan", Name: "Qwen Token Plan", Key: "sk-sp-1",
			Keys:        []provider.KeyAccount{{Key: "sk-sp-2"}},
			Chat:        "https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1",
			Models:      []string{"deepseek-v4.1-flash-1017"},
			RateWindows: []provider.RateWindow{{Start: "20:00", End: "24:00", Rate: 100}}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := settings.Save(settings.Settings{ModelPrices: map[string]settings.ModelPrice{
		"deepseek/deepseek-v4.1-flash":                 {Input: f(0.15), Output: f(0.60), CacheRead: f(0.015), CacheWrite: f(0)},
		"openrouter/deepseek/deepseek-v4.1-flash-1214": {Input: f(0.15), Output: f(0.60), CacheRead: f(0.015), CacheWrite: f(0)},
		"qwen-token-plan/deepseek-v4.1-flash-1017":     {Input: f(0.15), Output: f(0.60), CacheRead: f(0.015), CacheWrite: f(0)},
	}}); err != nil {
		t.Fatal(err)
	}
	// Saturday local hours avoid DeepSeek's weekday UTC peak in every timezone.
	inWin := time.Date(2026, 12, 12, 22, 30, 0, 0, time.Local)
	outWin := time.Date(2026, 12, 12, 10, 0, 0, 0, time.Local)
	old := priceClock
	defer func() { priceClock = old }()

	g := provider.Group{
		ID:      "ds",
		Name:    "DeepSeek",
		Members: []string{"qwen-token-plan/deepseek-v4.1-flash-1017", "deepseek/deepseek-v4.1-flash", "openrouter/deepseek/deepseek-v4.1-flash-1214"},
		Routing: provider.Cheapest,
	}

	// Outside the rate window: listed order kept and base price shown.
	priceClock = func() time.Time { return outWin }
	got := PlanGroup(g)
	if got.Rows[0].Provider != "qwen-token-plan" || got.Rows[0].Price == nil || got.Rows[0].Price.Input != 0.15 || got.Rows[0].Price.Output != 0.60 {
		t.Fatalf("outside window: first row %+v", got.Rows[0])
	}

	// Inside the rate window: both keys scaled ×100 and moved behind peers.
	priceClock = func() time.Time { return inWin }
	got = PlanGroup(g)
	if planOrder(got) != "deepseek openrouter qwen-token-plan qwen-token-plan" {
		t.Fatalf("inside window order: %q, rows: %+v", planOrder(got), got.Rows)
	}
	for _, r := range got.Rows[2:] {
		if r.Price == nil || r.Price.Input != 15 || r.Price.Output != 60 {
			t.Fatalf("inside window qwen price = %+v, want 15/60 (×100)", r.Price)
		}
	}

	// Provider keeping its own routing (In order) inside a Cheapest group:
	// still sorted behind cheaper peers and every key keeps its scaled price.
	p, err := provider.Find("qwen-token-plan")
	if err != nil {
		t.Fatal(err)
	}
	p.Routing = provider.Ordered
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	got = PlanGroup(g)
	if planOrder(got) != "deepseek openrouter qwen-token-plan qwen-token-plan" {
		t.Fatalf("ownRouting order: %q, rows: %+v", planOrder(got), got.Rows)
	}
	for _, r := range got.Rows[2:] {
		if r.Price == nil || r.Price.Input != 15 || r.Price.Output != 60 {
			t.Fatalf("ownRouting qwen price = %+v, want 15/60 (×100)", r.Price)
		}
	}

	// Nested ordered group inside an outer Cheapest group keeps its rows'
	// scaled prices too.
	if err := provider.SaveGroup(provider.Group{
		ID: "sub", Name: "Sub", Members: []string{"qwen-token-plan/deepseek-v4.1-flash-1017"}, Routing: provider.Ordered,
	}); err != nil {
		t.Fatal(err)
	}
	outer := provider.Group{
		ID: "outer-cheap", Name: "Outer", Members: []string{"group/sub", "deepseek/deepseek-v4.1-flash"}, Routing: provider.Cheapest,
	}
	got = PlanGroup(outer)
	if planOrder(got) != "deepseek qwen-token-plan qwen-token-plan" {
		t.Fatalf("nested cheap order: %q, rows: %+v", planOrder(got), got.Rows)
	}
	for _, r := range got.Rows[1:] {
		if r.Price == nil || r.Price.Input != 15 || r.Price.Output != 60 {
			t.Fatalf("nested cheap qwen price = %+v, want 15/60 (×100)", r.Price)
		}
	}
}
