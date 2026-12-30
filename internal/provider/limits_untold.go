package provider

import (
	"strings"

	"github.com/yetone/magpie/internal/lazyre"
)

// LimitsUntold says magpie knows nothing of how p's vendor counts its
// limits: a provider the user added, or a relay's or partner's key, that
// is not a vendor magpie has a preset for given as a custom one, nor a
// plan whose windows it reads. A vendor's own API, a subscription, a
// plugin's account and another computer's magpie have rules of their own.
func (p *Provider) LimitsUntold() bool {
	if p.Account != nil || !limitsUntoldAt(p.Preset) || p.IsOpenCode() || p.DashScope() || clineKeyCard(*p) || accountPlanOf(*p) != "" {
		return false
	}
	if _, ok := planQuotaSourceOf(*p); ok {
		return false
	}
	hosts := vendorPresets()
	for _, base := range []string{p.Chat, p.Responses, p.Anthropic} {
		if h := HostOf(base); h != "" && !limitsUntoldAt(hosts[h]) {
			return false
		}
	}
	return true
}

// limitsUntoldAt is LimitsUntold of a preset ("" for a custom provider):
// a relay's or a partner's, but for those whose limits are known to be of
// the whole key. OpenRouter counts a free tier by account and marks its
// shared pools, Vercel's pass and Synthetic's plan have windows of their
// own, and Workers AI gives an account so many neurons a day.
func limitsUntoldAt(preset string) bool {
	switch preset {
	case "openrouter", "vercel", "vercel-jev", "cloudflare-jev", "synthetic", "clinepass", "opencode-go", "opencode-zen":
		return false
	}
	return relayPreset(preset)
}

var (
	// thisModelWords speak of the model asked without its name.
	thisModelWords = lazyre.New(`(?i)\b(?:for|on|of|to) this (?:\w+ )?model\b|\bthis model(?:'s|’s| is| has)\b|\bper[- ]model\b|(?:该|此|当前|本)模型`)
	// wholeKeyWords speak of the key, its user, or their account, in the
	// words of the vendors and of the panels relays run: new-api's
	// 「用户额度不足」, 「该令牌额度已用尽」, "token quota is not enough" and
	// 「您已达到请求数限制」 (counted by user), sub2api's 「api key 7天限额已用完」
	// and "Concurrency limit exceeded for user", LiteLLM's "Budget has been
	// exceeded! Key=…" and "Rate limit exceeded for api_key: …". Not advice
	// ("upgrade your plan to increase your limit"), and not an account that
	// may be the relay's own (sub2api's "Concurrency limit exceeded for
	// account").
	wholeKeyWords = lazyre.New(`(?i)` + strings.Join([]string{
		`\b(?:your|this) ` + ownNouns + `(?:'s|’s)? (?:(?:has|have|is|was|been|already|currently|temporarily|its|the|daily|weekly|monthly|hourly|total|overall|maximum|max|rate|request|token|usage|api|concurrency) ){0,5}(?:limits?|quota|budget|usage|allowance|exceeded|reached|limited|exhausted)\b`,
		`\b(?:limit(?:ed)?|quota|budget|usage|allowance|requests)\b[^.\n]{0,40}\b(?:for|of|on|by) (?:(?:your|this) ` + ownNouns + `|api[ _-]?key|key|user|team|organi[sz]ation)\b`,
		`\bbudget has been exceeded\b`,
		`\b(?:token|user) quota (?:is )?(?:not enough|insufficient|exhausted|exceeded)\b|\binsufficient_(?:user|token)_quota\b|\bpre_consume_token_quota_failed\b`,
		`(?:用户|令牌|密钥|api ?key)[^，。；,;\n]{0,16}(?:额度|限额|配额|余额)`,
		`(?:您|你)的(?:套餐|账号|账户|帐号|帐户|令牌|密钥)[^，。；,;\n]{0,8}(?:额度|限额|配额|余额|用量|上限|限流)`,
		`(?:您|你)已达到(?:总)?请求数限制`,
	}, "|"))
	// upstreamClause is what a refusal says of the relay's upstream, whose
	// account and keys (「上游账号额度已用完」) are not the user's.
	upstreamClause = lazyre.New(`(?i)(?:上游|渠道|\bupstream\b|\bchannel\b)[^，。；,;.\n]*`)
)

const ownNouns = `(?:api[ _-]?key|key|account|organi[sz]ation|workspace|team|project|subscription|plan)`

func ModelLimitSaid(words []byte) bool {
	return thisModelWords.Match(words) || otherModels.Match(words)
}

func KeyLimitSaid(words []byte) bool {
	return wholeKeyWords.Match(upstreamClause.ReplaceAll(words, nil))
}
