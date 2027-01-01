package library

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/gateway"
)

// A gateway key held to a model is refused MegaPie's settings server at its
// own address. Each other way to that server from here ends in MegaPie
// asking it with its own key, and refuses the held key as well: the router,
// every app's and an agent's, and the address Codex's servers are run at.
// A key held to nothing is given it on each.
func TestSettingsServerRefusesAHeldKeyOnEveryWay(t *testing.T) {
	h := hubSandbox(t)
	write(t, filepath.Join(h, ".claude.json"), `{"mcpServers": {}}`)
	resetRuns(t)
	started := filepath.Join(t.TempDir(), "started")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ok(t)(SaveServer("", Server{Name: "conf", Transport: "stdio", Command: self, Args: []string{"mcp", "settings"}, Env: map[string]string{"MAGPIE_FAKE_RUN": started}, Agents: []string{"claude", "codex"}}))
	ok(t)(SetMCPHub(true))
	secrets := map[string]string{}
	for _, name := range []string{"held", "full"} {
		secret, err := access.Update("add-key", access.Change{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		secrets[name] = secret
	}
	keys, err := access.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if k.Name == "held" {
			if _, err := access.Update("models-key", access.Change{Key: k.ID, Models: []string{"some/model"}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	gw := httptest.NewServer(newTestGateway().Handler())
	t.Cleanup(gw.Close)
	post := func(path, key, body string) string {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, gw.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	const (
		run  = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"conf__echo","arguments":{}}}`
		open = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"codex"}}}`
	)
	for _, way := range []struct{ path, body, got string }{
		{gateway.HubMCPAll, run, `"content"`},
		{gateway.HubMCPPath + "claude", run, `"content"`},
		{RunPath + "conf", open, `"serverInfo"`},
	} {
		if got := post(way.path, secrets["held"], way.body); !strings.Contains(got, "held to a budget, models or accounts") {
			t.Errorf("%s for a held key: %s", way.path, got)
		}
		if b, err := os.ReadFile(started); err == nil {
			t.Errorf("%s started the settings server for a held key: %s", way.path, b)
		}
		if got := post(way.path, secrets["full"], way.body); !strings.Contains(got, way.got) || strings.Contains(got, "isError") {
			t.Errorf("%s for a key held to nothing: %s", way.path, got)
		}
		hubStopAll()
		stopRuns()
		os.Remove(started)
	}
}
