// Package appgateway connects the gateway to the local application's services.
package appgateway

import (
	"context"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/backup"
	"github.com/yetone/magpie/internal/claudecode"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/provider"
)

func New() *gateway.Server {
	s := gateway.New()
	s.Library = library.Hub{}
	s.Agents = agent.ForGateway()
	s.WhileServing = append(s.WhileServing,
		s.Agents.KeepCodexDeskFresh,
		backup.RunAuto,
		agent.KeepDshWired,
		func(ctx context.Context) { provider.KeepTimedOffWoken(ctx, agent.SyncCatalogSoon) },
		agent.KeepCursorLocalEnv,
		agent.KeepOpenMausBotListed,
		agent.KeepClaudeScience,
		agent.KeepClaudeMagpieCurrent,
		agent.KeepTelemetryAllOff,
		claudecode.KeepCurrent,
		library.KeepSkillsCurrent,
	)
	return s
}
