package gui

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/gateway"
)

func TestRoutingKeepsOriginalClient(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("APPDATA", filepath.Join(h, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(h, "AppData", "Local"))
	rec := httptest.NewRecorder()
	body := `{"count":{"client":"hermes-codex-thread-bridge","as":"codex"}}`
	Handler(nil, nil).ServeHTTP(rec, httptest.NewRequest("POST", "/api/usage/arrange", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy arrangement: %d %s", rec.Code, rec.Body)
	}
	routes := []gateway.Route{
		{ID: 1, Agent: "hermes-codex-thread-bridge", Provider: "deepseek", Model: "deepseek-v4"},
		{ID: 2, Agent: "claude", Provider: "deepseek", Model: "deepseek-v4"},
	}
	got := pricedRoutes(routes)
	if len(got) != 2 || got[0].Agent != "hermes-codex-thread-bridge" || got[1].Agent != "claude" {
		t.Fatalf("wrong client in routing: %+v", got)
	}
	if routes[0].Agent != "hermes-codex-thread-bridge" {
		t.Fatalf("the gateway's own route was renamed: %q", routes[0].Agent)
	}
}
