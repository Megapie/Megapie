package gui

import (
	"net/http"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/library/sections"
)

// keyMCPJSON is an MCP server a gateway key may be held to, with its
// tools, as its picker lists it.
type keyMCPJSON struct {
	Name      string   `json:"name"`
	Title     string   `json:"title,omitempty"`
	Tools     []string `json:"tools"`
	LocalOnly bool     `json:"localOnly,omitempty"`
	Own       bool     `json:"own,omitempty"` // one of magpie's own
}

func libraryKeyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/caller-keys/mcp", func(w http.ResponseWriter, r *http.Request) {
		if !sections.On("mcp") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		out := []keyMCPJSON{}
		for _, o := range gateway.OwnMCPTools(r.Context()) {
			m := keyMCPJSON{Name: o.Name, Title: o.Title, Tools: o.Tools, Own: true, LocalOnly: true}
			if m.Tools == nil {
				m.Tools = []string{}
			}
			out = append(out, m)
		}
		for _, s := range library.KeyMCPServers() {
			m := keyMCPJSON{Name: s.Name, Title: s.Title, Tools: []string{}, LocalOnly: s.HereOnly}
			for _, t := range s.Tools {
				m.Tools = append(m.Tools, t.Name)
			}
			out = append(out, m)
		}
		writeJSON(w, map[string]any{"servers": out})
	})
}
