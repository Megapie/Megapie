package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/pluginrt"
)

// The Gateway page lists the MCP servers a key can be held to, magpie's
// own and then the Library's, each with its tools, and keeps what was
// picked for it (wakaka on Discord).
func TestCallerKeyMCPRoutes(t *testing.T) {
	sandboxHome(t)
	if _, err := library.SaveServer("", library.Server{Name: "github", Transport: "http", URL: "http://127.0.0.1:1/mcp"}); err != nil {
		t.Fatal(err)
	}
	if _, err := library.SaveServer("", library.Server{Name: "project", Transport: "stdio", Command: "project-mcp", Hub: library.HubDirect}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	callerKeyRoutes(mux)
	libraryKeyRoutes(mux)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	var l struct{ Servers []keyMCPJSON }
	if w := request("GET", "/api/caller-keys/mcp", ""); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &l) != nil {
		t.Fatal(w.Code, w.Body)
	}
	var names []string
	for _, s := range l.Servers {
		names = append(names, s.Name)
		if s.Tools == nil {
			t.Fatalf("%s: tools null", s.Name)
		}
		if s.Name == "project" && !s.LocalOnly {
			t.Fatal("direct server offered for remote calls")
		}
		if s.Name == "magpie-browser" {
			t.Fatal("removed extension is offered")
		}
		if s.Name == "github" && (s.Own || s.LocalOnly) {
			t.Fatalf("github %+v", s)
		}
	}
	if !slices.Equal(names, []string{"github", "project"}) {
		t.Fatal("servers", names)
	}
	var s struct{ Keys []access.Key }
	if w := request("POST", "/api/caller-keys/add-key", `{"name":"Phone"}`); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &s) != nil {
		t.Fatal(w.Code, w.Body)
	}
	id := s.Keys[0].ID
	if w := request("POST", "/api/caller-keys/mcp-key", `{"key":"`+id+`","mcp":["github/search_code"]}`); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &s) != nil {
		t.Fatal(w.Code, w.Body)
	}
	if !slices.Equal(s.Keys[0].MCP, []string{"github/search_code"}) {
		t.Fatal("kept", s.Keys[0].MCP)
	}
	if w := request("POST", "/api/caller-keys/mcp-key", `{"key":"`+id+`","mcp":["github/"]}`); w.Code == 200 {
		t.Fatal("took a bad entry", w.Body)
	}
	if err := pluginrt.SetConfig("library", map[string]any{"disabled": "mcp"}); err != nil {
		t.Fatal(err)
	}
	if w := request("GET", "/api/caller-keys/mcp", ""); w.Code != http.StatusNotFound {
		t.Fatalf("MCP disabled: list returned %d", w.Code)
	}
	if err := pluginrt.SetConfig("library", map[string]any{"disabled": ""}); err != nil {
		t.Fatal(err)
	}
	if w := request("GET", "/api/caller-keys/mcp", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "github") {
		t.Fatal("MCP re-enabled", w.Code, w.Body)
	}
	// a fresh value: an omitted mcp would keep the last decode's
	s = struct{ Keys []access.Key }{}
	if w := request("POST", "/api/caller-keys/mcp-key", `{"key":"`+id+`","mcp":[]}`); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &s) != nil || len(s.Keys[0].MCP) != 0 {
		t.Fatal(w.Code, w.Body)
	}
}
