package library

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/settings"
)

// The MCP servers with no call in 30 days, offered to switch off or take
// out in one go on the Library's MCP page (gandli on X, after the Plugins
// page's: 30 days unused, off or out at once). A server is judged only
// where magpie sees every call of it: each call through the MCP router is
// written in the usage log (usage.ServerLastUsed), and nothing else is. So
// a server is left out when any agent given it has its own entry (the hub
// off, the server kept direct, an agent that can't take the router's entry
// or whose MCP file couldn't be read), or when a plugin manages it.
// Nothing records when a server was added, so magpie notes
// when it first saw each name (mcp-seen.json); one there before the note
// began counts as added at its last call, or at the note's start.

// ServerUnusedAfter is how long a server goes without a call to be offered.
const ServerUnusedAfter = 30 * 24 * time.Hour

// UnusedServer is a server offered: the days since its last call, or since
// it was added when it has none.
type UnusedServer struct {
	Name     string    `json:"name"`
	Days     int       `json:"days"`
	LastUsed time.Time `json:"lastUsed,omitzero"`
}

// seenFile is mcp-seen.json: when each server's name was first seen, and
// when the note began (Since): a name seen then was there before.
type seenFile struct {
	Since   time.Time            `json:"since"`
	Servers map[string]time.Time `json:"servers"`
}

func seenPath() string { return filepath.Join(settings.Dir(), "mcp-seen.json") }

var seenMu sync.Mutex

// seenNow is the note with every name in names, a new one seen now, and
// those gone taken out; false when it couldn't be read, which is unknown.
func seenNow(names []string, now time.Time) (seenFile, bool) {
	seenMu.Lock()
	defer seenMu.Unlock()
	var f seenFile
	b, err := os.ReadFile(seenPath())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		f = seenFile{Since: now, Servers: map[string]time.Time{}}
	case err != nil:
		return seenFile{}, false
	default:
		if json.Unmarshal(b, &f) != nil || f.Since.IsZero() {
			return seenFile{}, false
		}
		if f.Servers == nil {
			f.Servers = map[string]time.Time{}
		}
	}
	changed := err != nil
	for _, n := range names {
		if _, ok := f.Servers[n]; !ok {
			f.Servers[n] = now
			changed = true
		}
	}
	for n := range f.Servers {
		if !slices.Contains(names, n) {
			delete(f.Servers, n)
			changed = true
		}
	}
	if changed {
		out, _ := json.MarshalIndent(f, "", "  ")
		if edit.WriteAtomic(seenPath(), append(out, '\n')) != nil {
			return seenFile{}, false // a note not kept would start again tomorrow
		}
	}
	return f, true
}

// forgetSeen takes names out of the note, for servers taken out of the
// library: one added again by the name is seen anew. A note that can't
// be read is left as it is.
func forgetSeen(names ...string) {
	seenMu.Lock()
	defer seenMu.Unlock()
	b, err := os.ReadFile(seenPath())
	var f seenFile
	if err != nil || json.Unmarshal(b, &f) != nil {
		return
	}
	n := len(f.Servers)
	for _, name := range names {
		delete(f.Servers, name)
	}
	if len(f.Servers) != n {
		out, _ := json.MarshalIndent(f, "", "  ")
		_ = edit.WriteAtomic(seenPath(), append(out, '\n'))
	}
}

// UnusedServers are the servers magpie sees every call of that had none in
// ServerUnusedAfter, from last (usage.ServerLastUsed) and its ok.
func UnusedServers(last map[string]time.Time, ok bool, now time.Time) []UnusedServer {
	if !ok {
		return nil
	}
	l, err := load()
	if err != nil || !l.MCPHub {
		return nil
	}
	names := make([]string, 0, len(l.MCP))
	for _, s := range l.MCP {
		names = append(names, s.Name)
	}
	seen, ok := seenNow(names, now)
	if !ok {
		return nil
	}
	var r *reach
	var out []UnusedServer
	for _, s := range l.MCP {
		if s.Hidden || s.Bundle != "" || s.Bridge != "" || s.Hub == HubDirect || s.Name == HubEntry {
			continue
		}
		added, ok := seen.Servers[s.Name]
		if !ok {
			continue
		}
		at := last[s.Name]
		if !added.After(seen.Since) && !at.IsZero() && at.Before(added) {
			added = at // there before the note: added by its last call at least
		}
		ref := added
		if at.After(ref) {
			ref = at
		}
		if now.Sub(ref) < ServerUnusedAfter {
			continue
		}
		if r == nil {
			rr := reachNow(l)
			r = &rr
		}
		if !r.seesEvery(s) {
			continue
		}
		out = append(out, UnusedServer{Name: s.Name, Days: int(now.Sub(ref) / (24 * time.Hour)), LastUsed: at})
	}
	return out
}

// seesEvery is whether every agent given s reaches it through this
// computer's router.
func (r reach) seesEvery(s *Server) bool {
	for _, a := range s.Agents {
		if !inHub(s, a) {
			return false
		}
		if ready, ok := r.hubReady[a]; !ok || !ready {
			return false
		}
	}
	return true
}
