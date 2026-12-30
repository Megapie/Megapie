package provider

import (
	"bytes"
	"net/http"

	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/plugin/compat/agy"
)

// Throttle distinguishes a token window from a queue. A shared model queue
// says nothing about an individual account's allowance.
type Throttle uint8

const (
	NoThrottle Throttle = iota
	ModelQueue
	ConcurrencyQueue
	TokenRate
)

const (
	FailAuth       = "auth"
	FailRestricted = "restricted"
	FailCredit     = "credit"
	FailQuota      = "quota"
	FailRate       = "rate"
	FailOther      = "other"
)

// Refusal reads provider-specific evidence. An empty reason leaves the
// reply to the common HTTP and protocol rules.
func (p *Provider) Refusal(status int, sample, words []byte) (string, Throttle) {
	switch {
	case p.signInRefused(status, sample):
		return FailAuth, NoThrottle
	case p.AccountRestricted(status, words):
		return FailRestricted, NoThrottle
	case p.ModelQueued(status, sample):
		return FailOther, ModelQueue
	case p.tokenRateLimited(status, words):
		// Qwen Token Plan calls a concurrency limit a token limit (#6950).
		if p.Preset == "qwen-token-plan" || p.Host() == qianwenPlanHost {
			return FailRate, ConcurrencyQueue
		}
		return FailRate, TokenRate
	case p.AccountOverdue(status, words):
		return FailCredit, NoThrottle
	}
	if _, spent := p.SpentQuota(status, words); spent {
		return FailQuota, NoThrottle
	}
	return "", NoThrottle
}

// A plugin's renewal can fail in the host (502), with the sign-in
// already marked expired by X-Magpie-Sign-In.
func (p *Provider) signInRefused(status int, body []byte) bool {
	if status >= 400 && p.isClaudeAccount() && ClaudeSignInRequired(string(body)) {
		return true
	}
	if RevokedAccount(p.Account) && SignInRevoked(status, body) {
		return true
	}
	return (status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusBadGateway && p.IsPlugin()) && SignedOut().Out(p)
}

// RestrictionSaid recognizes a restriction that a relay already explained.
func RestrictionSaid(status int, body []byte) bool {
	return status >= 400 && (bytes.Contains(body, []byte(WBRestrictedHint)) || bytes.Contains(body, []byte(ZCodeRestrictedHint)) || bytes.Contains(body, []byte(CopilotToSHint)) ||
		SaysSuspended(body) || bytes.Contains(body, []byte(XAIDeniedHint)))
}

func (p *Provider) AccountRestricted(status int, words []byte) bool {
	return RestrictionSaid(status, words) || p.workBuddyRestricted(status, words) || p.AccountDisabled(status, words)
}

// AccountDisabled is specific to this account. A content restriction
// can also apply to the next account at the same provider.
func (p *Provider) AccountDisabled(status int, words []byte) bool {
	return status >= 400 && (p.claudeAccountOff(status, words) ||
		bytes.Contains(words, []byte(CopilotToSHint)) || p.PlanIneligible(status, words) || p.Suspension(status, words) != "" || p.XAIDenied(status, words))
}

func (p *Provider) PlanIneligible(status int, words []byte) bool {
	return p.Account != nil && p.Account.Agent == ChatGPTAPIID && SIWCNotEligible(status, words)
}

// ClaudeOffWords are Anthropic's, and Claude Code's, words for an account
// that can serve nothing more: its organization disabled ("API Error: 400
// {"type":"error","error":{"type":"invalid_request_error","message":"This
// organization has been disabled."}}", Claude Code's errors page; the
// same as a 403 permission_error), the claude.ai account put on hold
// ("Your account is on hold and can't use Claude Code. View details or
// appeal: https://claude.ai/restricted", account_on_hold), and an
// organization that turned off Claude subscription sign-in for Claude
// Code (oauth_org_not_allowed; the API's "OAuth authentication is
// currently not allowed for this organization."), and a flagged account's
// "Your account can't receive replies from Claude right now" (Claude's
// apps show it as 「您的账户暂时无法接收 Claude 的回复」; RiverOnVenus on X
// got 403s in a group with it; the English words are from a user's report,
// not Anthropic's docs). Either apostrophe, or "cannot". None is about the
// model or what was asked: the same request is served by another account.
var ClaudeOffWords = lazyre.New(`(?i)this organization has been disabled|account is on hold and can(?:'|\x{2019}|no)t use Claude|organization has disabled Claude subscription access|OAuth authentication is currently not allowed for this organization|account can(?:'|\x{2019}|no)t receive (?:replies|responses) from Claude`)

// claudeAccountOff says Anthropic turned p, a Claude subscription account
// or a key on Anthropic's own API, off (ClaudeOffWords). Read as any
// failure, a disabled account answered 400 and its group stopped there,
// its next members never asked (Ramon317317 on X: a Claude account
// flagged mid-use, and the group didn't move on); now it rests as one its
// vendor restricted, until an appeal, and the request goes on to the
// next member and the provider's other accounts (riskRefused leaves them
// in). A relay's same words are about the relay's own account behind it,
// and its other keys may still answer: read as any failure there.
func (p *Provider) claudeAccountOff(status int, words []byte) bool {
	if status < 400 || status >= 500 {
		return false
	}
	if a := p.Account; a != nil {
		if a.Agent != "claude" {
			return false
		}
	} else if HostOf(p.Base(Anthropic)) != "api.anthropic.com" {
		return false
	}
	return ClaudeOffWords.Match(words)
}

// googleToS is Google's 403 PERMISSION_DENIED for a Code Assist account it
// suspended: "This service has been disabled in this account for violation
// of Terms of Service. Please submit an appeal to continue using this
// product." (bestony on Discord, an Antigravity account, 11-06).
var googleToS = lazyre.New(`(?i)disabled in this account for violation of Terms of Service`)

// Suspension names the vendor whose suspension requires a manual check.
func (p *Provider) Suspension(status int, words []byte) string {
	if status == http.StatusForbidden && p.googleSignIn() && googleToS.Match(words) {
		return "Google"
	}
	return p.SuspendedBy(status, words)
}

func (p *Provider) googleSignIn() bool {
	if a := p.Account; a != nil && a.Agent == "gemini" {
		return true
	}
	id := p.PluginProvider()
	return id == "antigravity" || agy.IsProvider(id)
}
