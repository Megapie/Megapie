package agent

import (
	"github.com/yetone/magpie/internal/provider"
)

func init() {
	provider.AgentHere = agentHere
}

// agentHere says an agent of id is on this computer. One that can't be told yet counts as here.
func agentHere(id string) bool {
	for _, a := range All() {
		if a.ID != id {
			continue
		}
		if ok, known := a.DetectedAnswer(); ok || !known {
			return true
		}
	}
	return false
}
