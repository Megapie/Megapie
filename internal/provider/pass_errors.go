package provider

import (
	"strings"

	"github.com/yetone/magpie/internal/settings"
)

// ResolveRetryDefaults applies to the selected account's local copy only.
// A settings edit while it answers takes effect on the next selection.
func (p *Provider) ResolveRetryDefaults(s *settings.Settings) {
	if p.RetryCount == nil {
		p.RetryCount = s.RetryCount
	}
	if strings.TrimSpace(p.RetryCodes) == "" {
		p.RetryCodes = s.RetryCodes
	}
	if strings.TrimSpace(p.PassCodes) == "" {
		p.PassCodes = s.PassCodes
	}
}

// TakesPassErrors says PassErrors can be set for p: a provider of an API
// key, a preset vendor's or one the user added. A signed-in account and a
// plugin's provider never take it: magpie reads their errors to keep the
// account well (a sign-in to renew, a plan's window to wait out).
func (p *Provider) TakesPassErrors() bool {
	return p.Account == nil && hasEndpoint(*p) && !subscriptionID(p.ID)
}

// PassesErrors says the gateway hands p's errors to the agent as they came
// and asks it nothing again (PassErrors).
func (p *Provider) PassesErrors() bool {
	return p.PassErrors && p.TakesPassErrors()
}

// PassesStatus applies before a protocol can resend or change the request.
func (p *Provider) PassesStatus(status int) bool {
	if status < 400 {
		return false
	}
	return p.PassesErrors() || settings.CodesHave(settings.Codes(p.PassCodes), status)
}
