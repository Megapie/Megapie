package gateway

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/yetone/magpie/internal/claudecode"
	"github.com/yetone/magpie/internal/provider"
)

type agentInput struct {
	from  provider.Protocol
	body  []byte
	kind  string
	count bool
}

type agentIntent struct {
	model, why       string
	configured       ModelMove
	subagent, effort string
	effortOnMove     bool
	probeKind        string
	body             []byte
	limitOutput      bool
}

// A count may read the agent's settings but never starts a turn or remembers a pick.
func (s *Server) agentIntent(r *http.Request, agent, named string, in agentInput) (out agentIntent) {
	switch {
	case t3ClaudeCode(r):
		return s.t3Leads.intent(r, named, in.count)
	case agent == "claude-desktop":
		return s.Agents.desktopIntent(r, named, in)
	case agent == "claude":
		return s.Agents.claudeIntent(r, named, in)
	case agent == ScienceID:
		if !in.count {
			out.model = scienceTurn(named, in.body)
		}
	case isDshAgent(agent):
		return dshIntent(r, in)
	case agent == "agy":
		out.subagent = agySubagent(in.from, named)
	case claudeCodeInside(r, agent) && claudecode.ModelTier(named) != "":
		out.model, out.why = s.Agents.claudeTierStandIn(named), movedClaudeTier
	}
	return out
}

func (m *modelRoute) subagentTurn(r *http.Request, kind string, body []byte) string {
	known := m.subagentEffort != "" || m.subagent != nil && (m.agent == "claude" || m.agent == "claude-desktop")
	return subagentTurnOf(r, m.agent, kind, body, known)
}

func (m *modelRoute) catalogID(id string) string {
	if m.agent == "claude" {
		return strings.TrimSuffix(id, "[1m]")
	}
	return id
}

func (m *modelRoute) unknown(r *http.Request, clients *Agents) string {
	if m.moved != nil && m.id != m.named {
		return unknownModel(r, m.id, fmt.Sprintf(" (MegaPie sent this request for %q there)", m.named))
	}
	if m.moved == nil && magpieAliasAsked(m.id) {
		switch m.agent {
		case "claude-desktop":
			clients.desktopListCheck()
			return menuStale("Claude Desktop", m.id)
		case ScienceID:
			return menuStale("Claude Science", m.id)
		}
	}
	return unknownModel(r, m.named, "")
}

// WorkBuddy asks by the names in its picker (buddyIDs in internal/agent).
// Resolve that name before splitting a tier's effort (#536).
func requestedAt(agent, name string) (model, effort string) {
	switch agent {
	case "workbuddy", "workbuddy-ai":
		if id, ok := provider.AgentNamed(agent, name); ok {
			name = id
		}
	}
	return askedAt(name)
}

func requestKind(r *http.Request, from provider.Protocol, body []byte, metadata sessionMetadata) string {
	if kind := requestCallKind(r.Header, metadata); kind != "" {
		return kind
	}
	facts := factsOf(from, body)
	if facts.compact || unaryCompact(r) {
		return KindCompact
	}
	if facts.title {
		return KindTitle
	}
	return inferredKind(r, from, body)
}
