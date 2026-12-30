package gateway

import (
	"net/http"

	"github.com/yetone/magpie/internal/provider"
)

func (s *Server) testAgentRoute(r *http.Request, agent string, body []byte, kind string) modelRoute {
	m := requestedModel(agent, "fake/m1")
	m.apply(r, s.agentIntent(r, agent, m.named, agentInput{from: provider.Anthropic, body: body, kind: kind}), &s.Agents)
	return m
}
