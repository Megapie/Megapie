package gui

import (
	"log"
	"time"

	"github.com/yetone/magpie/internal/agent"
)

// hooks, vars for the tests
var (
	servedHere       = func() bool { return backend.OwnedAtStop() }
	quitDetect       = agent.Detected
	quitRestore      = agent.RestoreOnQuit
	startAgents      = agent.All
	startRewire      = agent.RewireOnStart
	endCodexAtQuit   = agent.EndCodexFailover
	portCodexAtQuit  = agent.PortCodexRollouts
	relayCodexAtQuit = agent.RelayOpenCodex
)

func finishAgentRoutesOnQuit() {
	serving := servedHere()
	if serving {
		if _, err := endCodexAtQuit(); err != nil {
			log.Println("codex failover:", err)
		}
	}
	portCodexAtQuit(3 * time.Second)
	if serving {
		if err := relayCodexAtQuit(); err != nil {
			log.Println("codex relay:", err)
		}
	}
}

func quitDisconnect() error {
	ids, err := quitRestore(quitDetect())
	if len(ids) > 0 {
		log.Printf("quit: %d agents put back as they were, for the next start", len(ids))
	}
	return err
}

// rewireAgentsOnStart connects again the agents a quit put back, unless
// the gateway is paused (the pause's own resume connects its agents).
func rewireAgentsOnStart() {
	if GatewayPaused() {
		return
	}
	if ids, _ := startRewire(startAgents()); len(ids) > 0 {
		log.Printf("start: %d agents connected again", len(ids))
	}
}
