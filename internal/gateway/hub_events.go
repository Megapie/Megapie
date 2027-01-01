package gateway

import (
	"io"
	"net/http"
	"sync"
	"time"
)

// The hub's event stream: Streamable HTTP's GET, which an MCP client
// opens after initialize for what the server says unasked. The hub says
// one thing there, notifications/tools/list_changed, whenever its
// Version changes, so a client lists its tools again: an agent sees a
// server added in the Library without starting again, and a magpie that
// has this one as a Remote magpie (library/bridge_mcp.go) lists this
// router's tools again rather than keep the ones it listed first, which
// it did until it was restarted (jjiabdhhdhjiann on X).

// hubWatchEvery is how often the hub's Version is read while a client
// holds the stream: the Library can be changed by another process (the
// window, the CLI), so it is looked at, not only told (Changes).
var hubWatchEvery = 2 * time.Second

// hubBeat is how often a quiet stream gets a comment, so a proxy or a
// tunnel between doesn't end it as idle.
var hubBeat = 25 * time.Second

const hubListChanged = "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n"

// A gateway polls its Library once for all subscribers, only while
// at least one client has an open event stream.
type hubWatchers struct {
	sync.Mutex
	subs    map[chan struct{}]bool
	last    string
	running bool
}

func (w *hubWatchers) watch(lib Library) (<-chan struct{}, func()) {
	c := make(chan struct{}, 1)
	w.Lock()
	if w.subs == nil {
		w.subs = make(map[chan struct{}]bool)
	}
	if !w.running {
		w.running = true
		go w.loop(lib, lib.Changes(), hubWatchEvery)
	}
	if len(w.subs) == 0 {
		w.last = lib.Version()
	}
	w.subs[c] = true
	w.Unlock()
	return c, func() {
		w.Lock()
		delete(w.subs, c)
		w.Unlock()
	}
}

func (w *hubWatchers) loop(lib Library, changes <-chan struct{}, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
		case <-changes:
			changes = lib.Changes()
		}
		w.Lock()
		if len(w.subs) == 0 {
			w.running = false
			w.Unlock()
			return
		}
		w.Unlock()
		version := lib.Version()
		w.Lock()
		if version != w.last {
			w.last = version
			for c := range w.subs {
				select {
				case c <- struct{}{}:
				default:
				}
			}
		}
		w.Unlock()
	}
}

// hubEvents holds the hub's event stream open: a list_changed whenever
// the hub's Version changes, a comment every hubBeat. It ends when the
// client goes or the gateway stops serving (streamsEnding).
func (s *Server) hubEvents(w http.ResponseWriter, r *http.Request) {
	var changes <-chan struct{}
	if s.Library != nil {
		var stop func()
		changes, stop = s.hubWatchers.watch(s.Library)
		defer stop()
	}
	rc := http.NewResponseController(w)
	defer rc.SetWriteDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	if id := r.Header.Get("Mcp-Session-Id"); id != "" {
		h.Set("Mcp-Session-Id", id)
	}
	w.WriteHeader(http.StatusOK)
	send := func(text string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := io.WriteString(w, text); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send(": MegaPie\n\n") {
		return
	}
	still := newStreamCheck(r)
	beat := time.NewTicker(hubBeat)
	defer beat.Stop()
	for {
		var text string
		select {
		case <-r.Context().Done():
			return
		case <-s.streamsEnding():
			return
		case <-changes:
			text = hubListChanged
		case <-beat.C:
			text = ": \n\n"
		}
		who, ok := still.current()
		if !ok || who.ReadOnly || who.MCPOff() || still.remote && !remoteHubAllowed(r, who) {
			return
		}
		if !send(text) {
			return
		}
	}
}
