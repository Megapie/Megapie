package gui

import (
	"net/http"
	"strings"

	"github.com/yetone/magpie/internal/library/sections"
)

// Both the window and the web UI keep their HTTP handler across toggles.
func libraryAccess(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		part := ""
		switch {
		case path == "/api/library", strings.HasPrefix(path, "/api/library/"):
			part = libraryPart(strings.TrimPrefix(path, "/api/library/"))
		case path == "/api/memory", strings.HasPrefix(path, "/api/memory/"):
			http.NotFound(w, r)
			return
		default:
			next.ServeHTTP(w, r)
			return
		}
		if !sections.On(part) {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func libraryPart(path string) string {
	part, action, _ := strings.Cut(path, "/")
	switch part {
	case "market", "check", "projects":
		part = strings.TrimPrefix(action, "found-")
	case "share":
		if action == "rules" {
			return "rules"
		}
		return "" // libShareRoutes checks the kind in the request body.
	}
	switch part {
	case "server", "servers", "server-off", "signin", "header", "market-server", "mcp-account", "mcp-signin", "mcp-signout", "mcp-icon":
		return "mcp"
	case "about", "skill", "skill-adopt", "skill-off", "skill-everywhere", "copy", "market", "download":
		return "skills"
	case "instr-preview":
		return "instructions"
	case "plugin", "plugin-tags", "claude", "claude-plugin":
		return "plugins"
	}
	return part
}
