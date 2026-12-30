package gateway

import (
	"log"
	"net/http"

	"github.com/yetone/magpie/internal/provider"
)

// named stays with the caller and the trace. id is the model or group
// the gateway will check, before a group chooses a member.
type modelRoute struct {
	agent, named, id, effort string
	moved                    *ModelMove
	subagent                 *SubagentPick
	subagentEffort           string
}

func requestedModel(agent, name string) modelRoute {
	id, effort := requestedAt(agent, name)
	id = unprefixed(id)
	return modelRoute{agent: agent, named: id, id: id, effort: effort}
}

func (m *modelRoute) move(to, why string) {
	if to == "" || to == m.named {
		return
	}
	m.id = to
	if why != "" {
		m.moved = &ModelMove{To: to, Why: why}
	}
}

func (m *modelRoute) mapped() bool {
	return m.moved != nil || m.subagent.Moved()
}

func (clients *Agents) modelOrGroup(r *http.Request, agent, id string) string {
	if own, ok := clients.ownFirst(r, agent, id); ok {
		return own
	}
	if group, ok := keyGroupFor(r, id); ok {
		return group
	}
	return id
}

func (m *modelRoute) apply(r *http.Request, intent agentIntent, clients *Agents) {
	m.move(intent.model, intent.why)
	if m.moved != nil {
		id, effort := askedAt(m.id)
		m.id = id
		if m.effort == "" {
			m.effort = effort
		}
	}
	m.id = clients.modelOrGroup(r, m.agent, m.id)
	if to := intent.configured.To; to != "" && to != m.id {
		if why := m.configuredRefusal(r, to); why != "" {
			log.Printf("gateway: %s keeps %s, refused %s: %s", intent.configured.Why, m.id, to, why)
		} else {
			m.move(to, intent.configured.Why)
		}
	}
	if to := intent.subagent; to != "" && to != m.named && to != m.id {
		m.subagent = &SubagentPick{Asked: m.named, To: to, Kept: m.configuredRefusal(r, to)}
		if m.subagent.Moved() {
			m.id = to
			if intent.effortOnMove {
				m.effort = intent.effort
			}
		}
	}
	if !intent.effortOnMove && intent.effort != "" {
		m.effort, m.subagentEffort = intent.effort, intent.effort
	}
}

func (m *modelRoute) configuredRefusal(r *http.Request, to string) string {
	if why := provider.Unserved(m.catalogID(to)); why != "" {
		return why
	}
	if who, held := keyHolds(r); (held || withGatewayKey(r)) && !keyGiven(r, who, held, to) {
		return "the gateway key may not use it"
	}
	return ""
}

type modelRefusal struct {
	status          int
	reason, message string
}

// A count that is always local must not fetch a provider's model list.
func (m *modelRoute) resolve(r *http.Request, p *provider.Provider, refresh bool) (string, bool, *modelRefusal) {
	model, ok := provider.ResolveTo(p, m.id)
	if !ok && refresh && provider.RelistForMissing(r.Context(), m.id) {
		model, ok = provider.ResolveTo(p, m.id)
	}
	if !ok {
		model, ok = claudeUnlistedTo(p, m.id)
	}
	if !m.mapped() {
		if msg, off := untickedRefusal(r, m.id); off {
			return "", false, &modelRefusal{http.StatusForbidden, "model unticked", msg}
		}
	}
	return model, ok, nil
}
