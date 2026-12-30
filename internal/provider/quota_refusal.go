package provider

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/plugin/compat"
)

// Vercel can report either Token Pass limit (vercel.com/docs/ai-gateway/token-pass).
var (
	vercelWindowWords = lazyre.New(`(?i)token pass 5-hour limit is used up`)
	vercelSpentWords  = lazyre.New(`(?i)token pass credits are used up`)
)

// QuotaRefusal describes an exhausted allowance. A rolling window has a
// known duration. A billing month renews on the account's own date.
type QuotaRefusal struct {
	Window  time.Duration
	Monthly bool
}

func (p *Provider) SpentQuota(status int, words []byte) (QuotaRefusal, bool) {
	if status == http.StatusPaymentRequired && p.Account != nil {
		// GitHub counts every Copilot 402 as QuotaExceeded (vscode-copilot-chat, chatMLFetcher).
		if p.Account.Agent == "copilot" {
			return QuotaRefusal{Monthly: true}, true
		}
		return QuotaRefusal{}, compat.PlanSpent(p.Account.UsageAgent(), words)
	}
	if p.Account == nil && (status == http.StatusTooManyRequests || status == http.StatusForbidden) && catalog.VercelGateway(p.Base(Chat)) {
		switch {
		case status == http.StatusTooManyRequests && vercelWindowWords.Match(words):
			return QuotaRefusal{Window: vercelPassSpan}, true
		case status == http.StatusForbidden && vercelSpentWords.Match(words):
			return QuotaRefusal{Monthly: true}, true
		}
	}
	return QuotaRefusal{}, false
}

// A ZCode trial and the signed-in account's other models have different limits (#3661).
func (p *Provider) TrialBlocked(model string, status int, words []byte) bool {
	return status >= 400 && compat.Trial(p.PluginProvider(), model) && EdgeBlocked(words) && !RestrictionSaid(status, words)
}

func (p *Provider) ModelRestriction(model string) bool {
	return compat.Trial(p.PluginProvider(), model)
}

func (p *Provider) ModelQuotaSpent(model string, status int, body, words []byte) bool {
	return resetsWhen.Match(words) && otherModels.Match(words) || paidModelOffered.Match(words) || p.dailyModelLimit(words) ||
		p.ModelRestriction(model) && compat.TrialSpent(model, status, VendorMessage(body))
}

// SharedPoolLimit says an OpenRouter free model was refused by the
// provider's shared pool, rather than by OpenRouter's account-wide free tier.
func SharedPoolLimit(body []byte) bool {
	var reply struct {
		Error struct {
			Metadata struct {
				LimitSource string `json:"limit_source"`
			} `json:"metadata"`
		} `json:"error"`
	}
	return json.Unmarshal(body, &reply) == nil && reply.Error.Metadata.LimitSource == "upstream_provider_shared_pool"
}
