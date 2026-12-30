package gui

import (
	"log"
	"sync"
	"sync/atomic"

	"github.com/yetone/magpie/internal/codexrelay"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/gui/core"
)

var served atomic.Pointer[gateway.Server]
var backend = core.New(&served)

// gatewayMu serializes decisions about taking over the port, restarting
// and pausing. A watcher must check again after waiting for the lock.
var gatewayMu sync.Mutex

func startBackend() { backend.Start(serveGateway) }

// StopServing closes shared browser access and drains this process's gateway.
func StopServing() {
	appPageServer.close()
	backend.Stop()
}

func ServedGateway() *gateway.Server { return served.Load() }

// takenSaid: the log has said the gateway's port is taken by one that
// doesn't answer, said once until it is free again.
var takenSaid atomic.Bool

// serveGateway starts the gateway here when no magpie has it: the one
// started, or nil.
func serveGateway() *gateway.Server {
	gatewayMu.Lock()
	defer gatewayMu.Unlock()
	return serveGatewayLocked()
}

func serveGatewayLocked() *gateway.Server {
	if backend.Context().Err() != nil {
		return nil
	}
	if gw := served.Load(); gw != nil {
		return gw
	}
	// paused by the user (gatewaypause.go): nothing serves it until resumed
	if GatewayPaused() {
		return nil
	}
	// handing over, the one there is this one's predecessor, which lets go
	// once this one listens beside it
	// so is the one that handed this one its socket, still finishing its
	// requests on it (gui/handover.go)
	if !gateway.Handover && !gateway.Inherited() {
		// the Codex relay a magpie quitting left at the port (codexrelay)
		// lets go of it, finishing the turns it streams
		codexrelay.Leave()
		// another magpie serving it: said on the page when its version
		// isn't this one's, and quit when it is an older copy of the app
		// with nothing in flight (gateway_older.go)
		if o := gateway.ServedBy(); o.Running {
			if !otherServes(o) {
				return nil
			}
			// the relay the one quit may have left at the port
			codexrelay.Leave()
		}
		// a magpie too busy to answer the question in time (a small
		// server, one starting), or another program, has the port: a
		// second listen only fails (K.Liu on Discord: magpie web beside
		// the service logged "bind: address already in use")
		if gateway.Taken() {
			if !takenSaid.Swap(true) {
				log.Printf("gateway: %s is taken but doesn't answer as MegaPie yet; this MegaPie serves the gateway once it is free", gateway.URL())
				// who has it, when that can be read: the page says it too
				if h, ok := gateway.NoteHeld(); ok {
					log.Printf("gateway: %s", h.Sentence())
				}
			}
			return nil
		}
	}
	takenSaid.Store(false)
	gatewayOther.Store(nil)
	gateway.ClearHeld()
	return backend.Serve()
}
