package gateway

import (
	"net/http"

	"github.com/yetone/magpie/internal/provider"
)

func (clients *Agents) desktopIntent(r *http.Request, named string, in agentInput) (out agentIntent) {
	sub := subOf(r.Header)
	code := claudeCodeAsks(r)
	if in.count {
		out.model, out.why = desktopConfigured(named, in.body, code)
	} else {
		var probe bool
		out.model, out.why, probe = clients.desktopMove(named, in.body, code, sub != "")
		if probe {
			out.probeKind = KindDesktopCheck
			out.body, _ = withTokenFloor(in.body, desktopProbeTokens)
		}
	}
	out.subagent, out.effort = desktopSubagent(sub, in.body)
	return out
}

func desktopSubagent(sub string, body []byte) (model, effort string) {
	if sub == "" {
		return "", ""
	}
	model, effort = provider.DesktopSubagentModel(), provider.DesktopSubagentEffort()
	if model == "" && effort == "" || !hasTools(body) || desktopSearchHelper("claude-desktop", body) {
		return "", ""
	}
	return model, effort
}

// Claude Code also labels tool-less helpers with the worker id. Desktop's
// search helper is excluded only when it has a served search tier.
func subagentTurnOf(r *http.Request, agent, kind string, body []byte, known bool) string {
	sub, _ := subagentOf(r.Header)
	if sub == "" || kind != "" || !known && (!hasTools(body) || desktopSearchHelper(agent, body)) {
		return ""
	}
	return sub
}
