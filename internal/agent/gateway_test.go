package agent

import "github.com/yetone/magpie/internal/gateway"

func agentGateway() *gateway.Server {
	s := gateway.New()
	s.Agents = ForGateway()
	return s
}
