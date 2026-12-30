package gateway

import (
	"net/http"

	"github.com/yetone/magpie/internal/provider"
)

const movedDshCompact = "dsh-compact"

func isDshAgent(agent string) bool {
	return agent == "dsh" || agent == "ds-bot" || agent == "dsh-desktop"
}

func dshIntent(r *http.Request, in agentInput) agentIntent {
	out := agentIntent{limitOutput: true}
	if in.count {
		in.kind = requestKind(r, in.from, in.body, requestSessionMetadata(r.Header, in.body))
	}
	if in.kind == KindCompact {
		out.configured = ModelMove{To: provider.DshCompactModel(), Why: movedDshCompact}
	}
	return out
}
