package provider

import (
	"slices"

	"github.com/yetone/magpie/internal/settings"
)

// What the app's Usage page hides from its Overview (onkashiko on X) is
// left out wherever an allowance is shown: the tray panel, the menu bar's cells, tooltip and Windows' tray figure,
// and the TUI's Usage page. Only what is shown: routing, caps and counting
// keep every card.

// ShownQuotas leaves out whole cards hidden on the Overview.
func ShownQuotas(qs []SubscriptionQuota, s *settings.Settings) []SubscriptionQuota {
	if qs == nil || len(s.UsageCardsHidden) == 0 {
		return qs
	}
	out := make([]SubscriptionQuota, 0, len(qs))
	for _, q := range qs {
		if QuotaCardHidden(q, s) && ShownPlanForBalance(q, qs, s) == nil {
			continue
		}
		out = append(out, q)
	}
	return out
}

// Older versions could hide a balance separately. On a visible plan
// the balance is part of that card (keyCards in the Usage page).
func ShownPlanForBalance(q SubscriptionQuota, qs []SubscriptionQuota, s *settings.Settings) *SubscriptionQuota {
	if quotaHideKind(q) != "balance" || q.Error != "" || q.AsOf != nil {
		return nil
	}
	plans, balances := 0, 0
	var unnamed *SubscriptionQuota
	for i, p := range qs {
		if p.Provider != q.Provider || p.From != q.From {
			continue
		}
		if quotaHideKind(p) == "balance" {
			balances++
		}
		if len(p.Windows) == 0 || p.Balance != "" || p.Error != "" {
			continue
		}
		plans++
		if QuotaCardHidden(p, s) {
			continue
		}
		if p.User == "" {
			unnamed = &qs[i]
		} else if p.Key != "" && q.Key != "" {
			if p.Key == q.Key {
				return &qs[i]
			}
		} else if p.User == q.User {
			return &qs[i]
		}
	}
	if plans == 1 && balances == 1 {
		return unnamed
	}
	return nil
}

// QuotaCardHidden is whether the Overview hides q's card: by QuotaHideKey,
// or, for one of a provider's keys, by the key's name the card had when an
// older magpie hid it (QuotaCardWas, #9103).
func QuotaCardHidden(q SubscriptionQuota, s *settings.Settings) bool {
	if len(s.UsageCardsHidden) == 0 {
		return false
	}
	if slices.Contains(s.UsageCardsHidden, QuotaHideKey(q)) {
		return true
	}
	was := QuotaCardWas(q)
	return was != "" && slices.Contains(s.UsageCardsHidden, was+"|"+quotaHideKind(q))
}

// QuotaHideKey is how the app keeps a hidden card (cardHideKey in
// page.js): its card id (QuotaCardID), then "|balance" for a balance
// alone, else "|plan".
func QuotaHideKey(q SubscriptionQuota) string {
	return QuotaCardID(q) + "|" + quotaHideKind(q)
}

func quotaHideKind(q SubscriptionQuota) string {
	if q.Balance != "" && len(q.Windows) == 0 && q.Plan == "" {
		return "balance"
	}
	return "plan"
}

// QuotaCardID names a card where magpie keeps a choice about it (the menu
// bar's settings.TrayUsages, the Overview's UsageCardsHidden; trayCardID
// in app.js): its provider, then the account when there is one, as two of
// one vendor can be signed in, or, on the card of one of a provider's
// keys, the key's fingerprint (Key). Not the key's name, which the user
// can change or give two keys alike (ManTouMT, #9103): a card hidden
// came back on a rename, and hiding one of two keys named alike hid both.
func QuotaCardID(q SubscriptionQuota) string {
	switch {
	case q.Key != "":
		return q.Provider + "|" + q.Key
	case q.User != "":
		return q.Provider + "|" + q.User
	}
	return q.Provider
}

// QuotaCardWas is, on the card of one of a provider's keys, the id a magpie
// before #9103 kept it by (the key's name as shown, User), still read as
// the card's where one is kept; "" on any other card.
func QuotaCardWas(q SubscriptionQuota) string {
	if q.Key == "" || q.User == "" {
		return ""
	}
	return q.Provider + "|" + q.User
}
