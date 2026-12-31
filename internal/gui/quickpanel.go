package gui

import (
	"cmp"
	"context"
	"errors"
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

func CachedPanelAllowances(focus string) []provider.SubscriptionQuota {
	cards := provider.CachedCards(time.Now())
	if len(cards) == 0 {
		return nil
	}
	return panelQuotas(cards, focus)
}

func PanelAllowances(ctx context.Context, focus string, all bool, id, user string) ([]provider.SubscriptionQuota, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	provider.UsageSeen()
	var err error
	var cards []provider.SubscriptionQuota
	switch {
	case id != "":
		err = provider.RefreshUsage(ctx, id, user)
		cards = provider.Quotas(provider.KeptOnly(ctx))
	case all:
		cards = provider.ReadAllCards(provider.WithFreshRemoteCards(ctx))
	default:
		if provider.AskUsageOnOpen() {
			ctx = provider.Asked(ctx)
		}
		cards = provider.Quotas(ctx)
	}
	return panelQuotas(cards, focus), errors.Join(err, ctx.Err())
}

func panelQuotas(qs []provider.SubscriptionQuota, focus string) []provider.SubscriptionQuota {
	prefs := settings.Ref()
	lang := TrayLanguage(prefs.Lang)
	qs = provider.InProviderOrder(qs)
	qs = provider.WithWindowStarts(qs, usage.Clock())
	qs = provider.WithWindowPeriods(qs)
	qs = provider.WithModelsOff(qs)
	qs = provider.WithAccountsOff(qs)
	cards := trayNotAsked(lang, qs)
	for _, c := range spendCaps(time.Now(), nil) {
		cards = append(cards, c.trayCard(lang))
	}
	return panelCards(cards, prefs, focus)
}

func panelCards(cards []provider.SubscriptionQuota, prefs *settings.Settings, focus string) []provider.SubscriptionQuota {
	cards, _ = provider.FoldShared(cards)
	now := time.Now()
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
		for i, w := range q.Windows {
			if w.ResetsAt == nil && w.NotReadSince == nil && w.ResetSecs > 0 {
				at := resetAt(w, *cmp.Or(q.ReadAt, q.AsOf, &now))
				q.Windows[i].ResetsAt = &at
			}
		}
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
