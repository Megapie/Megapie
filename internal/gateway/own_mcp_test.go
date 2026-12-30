package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/mcpauth"
	"github.com/yetone/magpie/internal/mcpauth/mcpauthtest"
)

// ownMCPNames asks the gateway for magpie's own MCP servers, as the chat
// page plugin does, and gives each one's name and path.
func ownMCPNames(t *testing.T, s *Server) map[string]string {
	t.Helper()
	r := httptest.NewRequest("GET", OwnMCPPath, nil)
	r.RemoteAddr = "127.0.0.1:50000"
	w := httptest.NewRecorder()
	lanGuard(s.Handler()).ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", OwnMCPPath, w.Code, w.Body)
	}
	var got struct {
		Servers []OwnMCP `json:"servers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Servers == nil {
		t.Fatalf("%s: %v %s", OwnMCPPath, err, w.Body)
	}
	out := map[string]string{}
	for _, m := range got.Servers {
		out[m.Name] = m.Path
	}
	return out
}

func TestOwnMCPNoneWhenNothingIsOn(t *testing.T) {
	fresh(t)
	if got := ownMCPNames(t, New()); len(got) != 0 {
		t.Fatalf("listed %v", got)
	}
}

func TestOwnMCPDoesNotOfferMediaForNativeModels(t *testing.T) {
	for _, setup := range []func(*testing.T) *Server{
		func(t *testing.T) *Server { s, _ := eyed(t); return s },
		func(t *testing.T) *Server { s, _ := easeled(t); return s },
	} {
		s := setup(t)
		got := ownMCPNames(t, s)
		for _, name := range []string{"magpie-vision", "magpie-image", mailboxServerName, "magpie-memory"} {
			if got[name] != "" {
				t.Errorf("%s still offered: %v", name, got)
			}
		}
	}
}

func TestOwnMCPDoesNotListRetiredPluginTools(t *testing.T) {
	fresh(t)
	if got := ownMCPNames(t, New()); got["magpie-tools"] != "" || got["magpie-web-search"] != "" {
		t.Fatalf("retired plugin tools: %v", got)
	}
}

// plugins#873 (duhu2000): the chat page reads the Library's servers from
// library.json and called a server magpie is signed in to with no
// sign-in. OwnMCPPath tells it, with no credential, each server magpie is
// signed in to: its name and URL, to match the Library's entry by both,
// and the path on this gateway that carries magpie's sign-in, which
// answers. A key held to other servers is told of none of them.
func TestOwnMCPListsSignedInServers(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	f := mcpauthtest.New(t)
	f.SignIn(t, "neon")
	token, _ := mcpauth.Token(t.Context(), "neon")
	h := lanGuard(New().Handler())
	list := func(hdr ...string) (string, []SignedInMCP) {
		t.Helper()
		r := httptest.NewRequest("GET", OwnMCPPath, nil)
		r.RemoteAddr = "127.0.0.1:50000"
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var got struct {
			SignedIn []SignedInMCP `json:"signedIn"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("%s: %d %s", OwnMCPPath, w.Code, w.Body)
		}
		return w.Body.String(), got.SignedIn
	}
	body, got := list()
	if len(got) != 1 || got[0] != (SignedInMCP{Name: "neon", URL: f.URL, Path: "/mcp/neon"}) {
		t.Fatalf("signed in: %+v", got)
	}
	if token == "" || strings.Contains(body, token) {
		t.Fatalf("the list carries the token (%q): %s", token, body)
	}

	// the path it names answers, with magpie's sign-in
	r := httptest.NewRequest("POST", got[0].Path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	r.RemoteAddr = "127.0.0.1:50000"
	r.Host = "127.0.0.1:3425"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || f.Seen.Get("Authorization") != "Bearer "+token {
		t.Fatalf("%s: %d %s, the server got %q", got[0].Path, w.Code, w.Body, f.Seen.Get("Authorization"))
	}

	other := keyHeldToMCP(t, "Other", "github")
	if _, got := list("Authorization", "Bearer "+other); len(got) != 0 {
		t.Fatalf("a key held to github is told of %+v", got)
	}
	neon := keyHeldToMCP(t, "Neon", "neon")
	if _, got := list("Authorization", "Bearer "+neon); len(got) != 1 || got[0].Name != "neon" {
		t.Fatalf("a key given neon: %+v", got)
	}
}

func TestRemovedGatewayRoutes(t *testing.T) {
	fresh(t)
	h := lanGuard(New().Handler())
	for _, path := range []string{"/mcp/magpie/web-search", "/mcp/magpie/tools", "/firecrawl/v2/search", "/v1/tools/fetch"} {
		r := httptest.NewRequest("POST", path, strings.NewReader("{}"))
		r.RemoteAddr = "127.0.0.1:50000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 404 {
			t.Errorf("POST %s returned %d, want 404", path, w.Code)
		}
	}
}
