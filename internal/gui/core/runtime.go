// Package core runs the gateway and the background work shared by
// the desktop and standalone web processes.
package core

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/appgateway"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/egress"
	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// Runtime owns a single process's gateway. Releasing the listening socket
// on pause or restart leaves the background services running.
type Runtime struct {
	ctx         context.Context
	cancel      context.CancelFunc
	start       sync.Once
	active      *atomic.Pointer[gateway.Server]
	mu          sync.Mutex
	stop        context.CancelFunc
	done        chan struct{}
	ownedAtStop bool
}

// New publishes each live gateway to active. The application reads it
// when a request arrives, including requests from pages opened earlier.
func New(active *atomic.Pointer[gateway.Server]) *Runtime {
	ctx, cancel := context.WithCancel(context.Background())
	return &Runtime{ctx: ctx, cancel: cancel, active: active}
}

func (r *Runtime) Context() context.Context { return r.ctx }

// Start keeps trying to acquire the gateway while another process owns
// its port. The application decides when a pause or a handover allows it.
func (r *Runtime) Start(acquire func() *gateway.Server) {
	r.start.Do(func() {
		if r.ctx.Err() != nil {
			return
		}
		gateway.Window = true
		gateway.TellOwner()
		acquire()
		if r.ctx.Err() != nil {
			return
		}
		go r.Watch(r.ctx, 15*time.Second, acquire)
		r.warm()
	})
}

func (r *Runtime) Watch(ctx context.Context, every time.Duration, acquire func() *gateway.Server) {
	for {
		var retry <-chan time.Time
		var stopped <-chan struct{}
		if r.active.Load() == nil {
			retry = time.After(every)
		} else {
			stopped = r.Done()
		}
		select {
		case <-ctx.Done():
			return
		case <-r.ctx.Done():
			return
		case <-stopped:
		case <-retry:
			if r.active.Load() == nil {
				acquire()
			}
		}
	}
}

// Serve starts at most one gateway, even if a watcher and the user
// both observed the port becoming free.
func (r *Runtime) Serve() *gateway.Server {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx.Err() != nil {
		return nil
	}
	if gw := r.active.Load(); gw != nil {
		return gw
	}
	gw := appgateway.New()
	ctx, stop := context.WithCancel(r.ctx)
	done := make(chan struct{})
	r.stop, r.done = stop, done
	r.active.Store(gw)
	go func() {
		defer close(done)
		defer stop()
		if err := gw.ListenAndServe(ctx); err != nil {
			log.Println("gateway:", err)
		}
		r.active.CompareAndSwap(gw, nil)
	}()
	return gw
}

// Done closes when the most recently started gateway finishes draining.
func (r *Runtime) Done() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done
}

// Release waits for the current gateway before another can start.
func (r *Runtime) Release() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stop != nil {
		r.stop()
		<-r.done
		r.stop = nil
	}
	r.active.Store(nil)
}

// Stop drains the gateway permanently. Preserve ownership for restoring
// agent routes without publishing a server that has stopped listening.
func (r *Runtime) Stop() {
	r.mu.Lock()
	if r.ctx.Err() == nil {
		r.ownedAtStop = r.active.Load() != nil
		r.cancel()
	}
	done := r.done
	r.mu.Unlock()
	if done != nil {
		<-done
	}
	r.active.Store(nil)
}

func (r *Runtime) OwnedAtStop() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ownedAtStop
}

func (r *Runtime) warm() {
	// Claude's way out looked up in this process, for its editor, the
	// line over Providers and the tray, when another magpie serves the
	// gateway too (egress.Keep: one at a time with the gateway's)
	go egress.Keep(r.ctx, provider.HasClaudeAccounts)

	// the usage log parsed now, not when the tray panel first asks for
	// today's calls (CyberCaius)
	go func() {
		// its files looked at once a second, as the warm-up's (#1665)
		defer filememo.Hold()()
		usage.ReadAhead()
	}()
	// Codex's background app-server, restarted when it has the list from
	// before a change and no codex session is on it (luci)
	go agent.KeepCodexDaemonCurrent(r.ctx)
	// the compactions magpie made in Codex's threads written as Codex's
	// own, so a thread goes on when Codex talks to OpenAI itself
	go agent.KeepCodexRolloutsPortable(r.ctx)
	// Model lists are fetched, never compiled in: whatever the agents can see
	// comes from the models.dev catalog plus each vendor's own /models answer.
	// Keep both halves warm without making the user click anything.
	go func() {
		// the copy magpie ships with, on a first run or over an older
		// one: models.dev may not be reachable (creeksuen on X)
		catalog.Seed()
		if catalog.Source() == "" {
			// no catalog file at all (the copy couldn't be written):
			// fetched before the lists below are made of it
			ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
			if err := catalog.Sync(ctx); err != nil {
				log.Println("catalog:", err)
			}
			cancel()
		}
		// fetched now when stale, beside the lists below rather than
		// before them, so a models.dev that hangs holds nothing up; a
		// fetch tells the agents (catalog.Changed). Then again each day
		// it stays open, for new models' prices, and soon after a fetch
		// that failed.
		if r.ctx.Err() != nil {
			return
		}
		go catalog.KeepFresh()
		// A signed-in agent's list exists only at the vendor; fill it in the
		// first time so the picker never shows a stale snapshot.
		provider.FetchNewAtStart(20 * time.Second)
		// lists an older magpie wrote into agents' files, without what
		// it has learnt since (context windows, providers added)
		agent.SyncCatalog()
	}()
}
