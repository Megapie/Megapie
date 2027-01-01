package gateway

import (
	"github.com/yetone/magpie/internal/provider"
)

// traePlan1005 is what the Trae plugin answers for a model the account's
// plan doesn't offer (plugins#1501).
const traePlan1005 = `{"error":{"message":"Trae CN: the model glm-5.4 is not available to this account's plan (Pro+) (code 1005, plan 2)"}}`

// planCand is user's account of the plugin's, asked for model.
func planCand(plug, user, model string) candidate {
	p := provider.PluginAccountForTest(plug, plug, plug)
	p.Account.User = user
	return candidate{p: p, model: model, rest: plug + "@" + user}
}
