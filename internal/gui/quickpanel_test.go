package gui

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func TestPanelCardsFollowOverview(t *testing.T) {
	cards := []provider.SubscriptionQuota{
		{Provider: "other", Balance: "$3"},
		{Provider: "hidden", Balance: "$5"},
		{Provider: "relay", User: "A", Key: "a", Windows: []provider.QuotaWindow{{Used: 60}}},
		{Provider: "relay", User: "A", Key: "a", Balance: "$7", SharedBalance: "a"},
		{Provider: "relay", User: "B", Key: "b", Balance: "$7", SharedBalance: "a"},
		{Provider: "remote/vendor", From: "Office", Balance: "$12"},
	}
	prefs := &settings.Settings{UsageOrder: []string{"remote", "team", "other"}, UsageBound: map[string]string{"relay": "team"}, UsageCardsHidden: []string{provider.QuotaHideKey(cards[1])}}
	shown := panelCards(cards, prefs, "")
	if len(shown) != 3 || shown[0].Provider != "relay" || shown[0].Balance != "$7" || len(shown[0].Windows) != 1 || shown[1].Provider != "other" || shown[2].From != "Office" {
		for _, c := range shown {
			t.Log(c.Provider, c.User, c.Balance, len(c.Windows))
		}
		t.Fatal("the relay plan and its shared balance should appear once, in the Overview order, before remote cards")
	}
	shown = panelCards(cards, prefs, "hidden")
	if len(shown) != 4 || shown[0].Provider != "hidden" || len(panelCards(cards, prefs, "")) != 3 {
		t.Error("opening a hidden card from the tray should show it first just for that opening")
	}
}
