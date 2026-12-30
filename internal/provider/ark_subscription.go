package provider

import (
	"net"
	"strings"

	"github.com/yetone/magpie/internal/lazyre"
)

// Volcengine Ark, docs.volcengine.com/docs/82379/1299023.
// A translated error may retain the expired plan message without its code.
var (
	arkAccountCodes = lazyre.New(`"code"\s*:\s*"(?:InvalidSubscription|AccountOverdueError|OperationDenied\.ServiceOverdue)"`)
	arkPlanWords    = lazyre.New(`(?i)does not have a valid [a-z ]{0,24}subscription,? or your subscription has expired`)
)

// AccountOverdue identifies an expired subscription or an overdue balance
// on a vendor key. A relay using the same code answers for its own account.
func (p *Provider) AccountOverdue(status int, words []byte) bool {
	if status < 400 || status >= 500 || !p.arkKey() {
		return false
	}
	return arkAccountCodes.Match(words) || arkPlanWords.Match(words)
}

func (p *Provider) arkKey() bool {
	if p.Account != nil || p.IsPlugin() || p.IsRemoteMagpie() {
		return false
	}
	if p.Preset == "volcengine" {
		return true
	}
	for _, to := range [...]Protocol{Chat, Responses, Anthropic} {
		h := HostOf(p.Base(to))
		if strings.Contains(h, ":") {
			if host, _, err := net.SplitHostPort(h); err == nil {
				h = host
			}
		}
		if arkHost(h) {
			return true
		}
	}
	return false
}
