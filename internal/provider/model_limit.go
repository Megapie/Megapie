package provider

import (
	"bytes"
	"net/http"
	"strings"

	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/plugin/compat/agy"
)

var (
	claudeFamilyWords = lazyre.New(`(?:hit|reached) your ([a-z][a-z0-9.]*) limit`)
	// otherModels: a refusal that says the account's other models still
	// answer ("切换其他模型", "switch to the other models"): its limit is
	// the model's, and the model alone rests
	otherModels = lazyre.New(`(?i)switch(?:ing)? to (?:the )?other models?|切换(?:到)?其他模型`)
	// paidModelOffered: a refusal of a free model's allowance that points
	// to the paid one on the same key: Token Harbor's "Use the paid model
	// 'deepseek-v4.1-flash' to keep going" (Boss_Xiaoyin on X). The free
	// model's allowance is spent, not the key: the free model alone rests.
	paidModelOffered = lazyre.New(`(?i)\b(?:use|switch to|try) (?:the|a) paid model\b`)
	// words of a window that counts every model of a Claude account
	claudeWindowWords = lazyre.New(`5.?hour|five.?hour|session|weekly|7.?day|seven.?day|usage limit|your limit|organization|overage|extra usage`)
)

// ModelLimit reports whether the rate or quota applies to the selected
// model alone. A relay must identify the upstream limit (#10633).
func (p *Provider) ModelLimit(model string, header http.Header, words []byte, rate bool) bool {
	return model != "" && (p.namesLimit(model, words) || agy.ModelLimit(words, p.googleSignIn()) || rate && p.claudeModelRate(header, words))
}

func (p *Provider) LocalToolFailure(words []byte) bool {
	return p.IsPlugin() && agy.ToolsUnloaded(words)
}

// claudeModelRate says a Claude account's 429 rate_limit_error, which names
// no window, is the limit of the model it was sent for: Anthropic counts
// rate limits per model (kaitokiku on X: Fable rate limited rested the
// account, and Opus showed "限流 · 42 分钟后恢复" with it, though Opus
// answered). A refusal of the account's allowance rests the account: the
// 5-hour, session, weekly or usage words (failQuota, never failRate), or
// anthropic-ratelimit-unified headers whose representative claim is a
// window that counts every model.
func (p *Provider) claudeModelRate(header http.Header, words []byte) bool {
	if p.Account == nil || p.Account.UsageAgent() != "claude" {
		return false
	}
	if claim := strings.ToLower(header.Get("anthropic-ratelimit-unified-representative-claim")); claim != "" {
		switch claim {
		case "five_hour", "seven_day", "overage", "session", "weekly":
			return false
		}
	}
	return !claudeWindowWords.Match(bytes.ToLower(words))
}

// namesLimit says a rate or quota refusal names the model in the vendor's
// words, as the vendors that count per model do: OpenAI's "Rate limit
// reached for gpt-4o in organization … on tokens per min", Groq's "Rate
// limit reached for model `llama-3.3-70b-versatile` … on tokens per day",
// Gemini's quota failure with the model in its quotaDimensions (#2120324393599729686,
// WJaunita45604 on X). The limit is that model's, on that key or account:
// its other models are still asked, where the whole key used to rest until
// the one model came back. A refusal that names no model, or another, is the
// key's or account's, but for a provider whose limits magpie knows nothing
// of (unsaidLimit); and so is one for want of credit, a balance every model
// draws on.
func (p *Provider) namesLimit(model string, words []byte) bool {
	words = bytes.ToLower(words)
	name := strings.ToLower(model)
	if namesModelID(words, name) || p.claudeFamilyLimit(name, words) {
		return true
	}
	// a name the router prefixed (vendor/model) is said without it
	if i := strings.LastIndexByte(name, '/'); i >= 0 && i < len(name)-1 {
		return namesModelID(words, name[i+1:])
	}
	return false
}

// claudeFamilyLimit says a Claude account's refusal is its own limit for
// the family of model, as Claude Code words it: "You've reached your Fable
// limit. Run /usage-credits to continue or switch models with /model"
// (YsiCing on X: Opus was refused with it, its quota left). The family is
// the word between "your" and "limit", found in the model's id. The
// account-wide windows say "usage", "session", "weekly", "5-hour"
// or nothing ("You've hit your limit"), and rest the account.
func (p *Provider) claudeFamilyLimit(model string, words []byte) bool {
	if p.Account == nil || p.Account.UsageAgent() != "claude" {
		return false
	}
	m := claudeFamilyWords.FindSubmatch(words)
	if m == nil {
		return false
	}
	switch fam := string(m[1]); fam {
	case "usage", "session", "weekly", "monthly", "daily", "hourly", "rate", "plan", "message", "credit", "credits", "free", "extra", "overage":
		return false
	default:
		return strings.Contains(model, fam)
	}
}

// namesModelID says name stands in words as a whole id: not the front of a
// longer one (gpt-4o in gpt-4o-mini), nor the end of one. A full stop or
// colon that ends a sentence still ends the id.
func namesModelID(words []byte, name string) bool {
	n := []byte(name)
	if len(n) == 0 {
		return false
	}
	idByte := func(b byte) bool {
		return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '-' || b == '_' || b == '.'
	}
	for from := 0; ; {
		i := bytes.Index(words[from:], n)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(n)
		from = i + 1
		if i > 0 && (idByte(words[i-1]) || words[i-1] == ':' && i > 1 && idByte(words[i-2])) {
			continue
		}
		if end < len(words) {
			b := words[end]
			if idByte(b) && !(b == '.' && (end+1 == len(words) || !idByte(words[end+1]))) {
				continue
			}
		}
		return true
	}
}
