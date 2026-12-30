package gateway

import (
	"context"
	"net/http"
	"net/url"
	"slices"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/library/sections"
	"github.com/yetone/magpie/internal/mcpauth"
)

// OwnMCPPath lists the MCP servers running in this gateway.
const OwnMCPPath = "/v1/magpie/mcp"

// OwnMCP is one of magpie's own MCP servers, as OwnMCPPath lists it.
type OwnMCP struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Path  string `json:"path"` // on this gateway, Streamable HTTP
}

// ownMCP are magpie's own MCP servers that are on now.
func ownMCP() []OwnMCP {
	out := []OwnMCP{}
	if !sections.On("mcp") {
		return out
	}
	if SettingsMCP != nil {
		out = append(out, OwnMCP{settingsServerName, "MegaPie Settings", SettingsMCPPath})
	}
	return out
}

func (s *Server) ownMCPList(w http.ResponseWriter, r *http.Request) {
	// a gateway key held to some MCP servers is told of those alone
	who := access.Caller(r.Context())
	ss := slices.DeleteFunc(ownMCP(), func(o OwnMCP) bool { ok, _ := who.MCPServer(o.Name); return !ok })
	out := map[string]any{"servers": ss}
	// told only to whom mcpProxy lends the sign-ins
	if local(r) || sharedWith(r) {
		out["signedIn"] = signedInMCP(who)
	}
	writeJSON(w, 200, out)
}

// SignedInMCP is a server magpie is signed in to, as OwnMCPPath lists it
// for an app that reads the Library's servers from library.json itself
// (the community chat page, plugins#873): it showed Signed in in the
// Library and failed to connect from the chat, which sent the server no
// sign-in. The app matches a Library entry by its name and its URL both
// (a sign-in to another URL under the same name is not that entry's) and,
// for a streamable HTTP entry, calls Path on this gateway, which carries
// magpie's sign-in to the server (mcpProxy), as an agent is given it
// (library's through). Nothing in it is a credential: the token stays in
// magpie, which renews it.
type SignedInMCP struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Path string `json:"path"`
}

// signedInMCP are the servers magpie is signed in to that the caller's key
// may use.
func signedInMCP(who access.Identity) []SignedInMCP {
	out := []SignedInMCP{}
	for _, m := range mcpauth.Servers() {
		if ok, _ := who.MCPServer(m.Name); !ok {
			continue
		}
		if u, err := url.Parse(m.URL); err != nil || u.Scheme != "http" && u.Scheme != "https" {
			continue
		}
		out = append(out, SignedInMCP{Name: m.Name, URL: m.URL, Path: "/mcp/" + url.PathEscape(m.Name)})
	}
	return out
}

// OwnMCPTools lists the servers and tools a gateway key can use.
func OwnMCPTools(ctx context.Context) []OwnMCPServer {
	out := []OwnMCPServer{}
	for _, o := range ownMCP() {
		s := OwnMCPServer{Name: o.Name, Title: o.Title}
		switch o.Name {
		case settingsServerName:
			s.Tools = settingsToolNames()
		}
		out = append(out, s)
	}
	return out
}

// OwnMCPServer is one of magpie's own MCP servers with its tools' names.
type OwnMCPServer struct {
	Name  string   `json:"name"`
	Title string   `json:"title"`
	Tools []string `json:"tools"`
}
