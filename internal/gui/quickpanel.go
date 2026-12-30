package gui

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

func PanelToday() usage.Totals { return trayTotalSum(usage.Today) }

func PanelCount(n int) string { return trayCount(TrayLanguage(settings.Shared().Lang), n) }

func PanelCost(amount float64) string {
	currency, rate := currencyRate(settings.Shared().Currency)
	return usage.FormatCost(amount, currency, rate)
}

func PanelAllowances(ctx context.Context, focus string, all bool, id, user string) []provider.SubscriptionQuota {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch {
	case id != "":
		provider.RefreshUsage(ctx, id, user)
	case all:
		provider.AskEveryClaudeUsage()
		ctx = provider.Asked(ctx)
	case provider.AskUsageOnOpen():
		ctx = provider.Asked(ctx)
	}
	provider.UsageSeen()
	prefs := settings.Ref()
	lang := TrayLanguage(prefs.Lang)
	cards := trayNotAsked(lang, quotaCards(ctx))
	for _, c := range spendCaps(time.Now(), nil) {
		cards = append(cards, c.trayCard(lang))
	}
	return panelCards(cards, prefs, focus)
}

func panelCards(cards []provider.SubscriptionQuota, prefs *settings.Settings, focus string) []provider.SubscriptionQuota {
	cards, _ = provider.FoldShared(cards)
	shown := make([]provider.SubscriptionQuota, 0, len(cards))
	for _, q := range cards {
		if q.Off && provider.QuotaCardID(q) != focus {
			continue
		}
		had := len(q.Windows) > 0
		q.Windows = slices.DeleteFunc(slices.Clone(q.Windows), func(w provider.QuotaWindow) bool { return w.ModelsOff })
		if had && len(q.Windows) == 0 && q.Balance == "" && q.Error == "" {
			continue
		}
		q.Windows = provider.PooledWindows(q.Windows)
		shown = append(shown, q)
	}
	for i, q := range shown {
		if q.Balance != "" {
			if plan := provider.ShownPlanForBalance(q, shown, prefs); plan != nil {
				plan.Balance = q.Balance
				shown[i] = provider.SubscriptionQuota{}
			}
		}
	}
	shown = slices.DeleteFunc(shown, func(q provider.SubscriptionQuota) bool {
		if q.Provider == "" {
			return true
		}
		if provider.QuotaCardID(q) == focus {
			return false
		}
		if strings.HasPrefix(q.Provider, "spend:") {
			return slices.Contains(prefs.UsageCardsHidden, q.Provider+"|spend")
		}
		return provider.QuotaCardHidden(q, prefs)
	})
	rank := map[string]int{}
	for i, id := range prefs.UsageOrder {
		rank[id] = i - len(prefs.UsageOrder)
	}
	at := func(q provider.SubscriptionQuota) int {
		host := prefs.UsageBound[q.Provider]
		if host == "" && q.From != "" {
			host, _, _ = strings.Cut(q.Provider, "/")
		}
		return min(rank[q.Provider], rank[host])
	}
	group := func(q provider.SubscriptionQuota) int {
		if focus != "" && provider.QuotaCardID(q) == focus {
			return -1
		}
		if strings.HasPrefix(q.Provider, "spend:") {
			return 3
		}
		if q.From == "" {
			return 0
		}
		if strings.Contains(q.Provider, "/") {
			return 2
		}
		return 1
	}
	slices.SortStableFunc(shown, func(a, b provider.SubscriptionQuota) int {
		return cmp.Or(cmp.Compare(group(a), group(b)), cmp.Compare(at(a), at(b)), cmp.Compare(rank[a.Provider], rank[b.Provider]))
	})
	return shown
}
