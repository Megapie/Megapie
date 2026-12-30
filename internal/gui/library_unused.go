package gui

import (
	"net/http"
	"time"

	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/usage"
)

// libraryUnusedRoutes: the Library's MCP servers with no call through the
// router in 30 days (library.UnusedServers), offered on its MCP page to
// switch off or take out in one go (gandli on X). Switching off and
// taking out are the page's own (servers/on, servers/remove-all).
func libraryUnusedRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/library/servers/unused", func(rw http.ResponseWriter, r *http.Request) {
		last, ok := usage.ServerLastUsed()
		idle := library.UnusedServers(last, ok, time.Now())
		if idle == nil {
			idle = []library.UnusedServer{}
		}
		writeJSON(rw, map[string]any{"servers": idle})
	})
}
