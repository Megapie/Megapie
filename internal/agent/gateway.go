package agent

import "github.com/yetone/magpie/internal/gateway"

func ForGateway() gateway.Agents {
	return gateway.Agents{
		Config:       GenerateJSON,
		SharedModels: sharedAgentModels,
		Doctor:       Doctor,
		DoctorModels: DoctorModels,
		SetToGroup:   SetToGroup,
		SyncCatalog:  SyncCatalogSoon,

		StandIn:            StandIn,
		ClassifierStandIn:  ClassifierStandIn,
		ClaudeSubagent:     ClaudeSubagent,
		ClaudeCheckFor:     claudeCheckFor,
		DesktopListApplied: DesktopListApplied,

		CodexOwnOnly:     CodexOwnOnly,
		CodexModelNow:    CodexModelNow,
		CodexDeskMissing: codexDeskMissing,

		OpenCodeModels: openCodeModels,
		ToolSearch:     ToolSearch(),

		AntigravityCatalog: AntigravityCatalog(),
		AgySaved:           agySaved,
	}
}

func ToolSearch() gateway.ToolSearch {
	return gateway.ToolSearch{HubSearchOff: HubSearchOff, HubFindsFrom: HubFindsFrom}
}

func AntigravityCatalog() gateway.AntigravityCatalog {
	return gateway.AntigravityCatalog{AntigravityStart: antigravityStart, AntigravityTiers: antigravityTierModels}
}

func codexDeskMissing() bool {
	home, _ := homes()
	if codexProfileOnly(here(home)) {
		return false
	}
	a := codex(home)
	return a.DeskMissing != nil && a.DeskMissing()
}
