package appgateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// here is a home of its own with these files in it, and OpenCode and Codex
// installed.
func here(t *testing.T, files map[string]string) string {
	t.Helper()
	home := testenv.TempDir(t)
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	bin := filepath.Join(home, "bin")
	for _, name := range []string{"codex", "opencode"} {
		testenv.Program(t, filepath.Join(bin, name), "#!/bin/sh\n")
	}
	t.Setenv("PATH", bin)
	for name, body := range files {
		p := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

// serve runs the gateway that the app, megapie web and megapie serve run,
// until the file reads as has wants it, and returns it.
func serve(t *testing.T, file string, has func(string) bool) string {
	t.Helper()
	t.Setenv("MAGPIE_ADDR", "127.0.0.1:0")
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- New().ListenAndServe(ctx) }()
	defer func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if has(string(b)) {
			return string(b)
		}
		if time.Now().After(deadline) {
			t.Fatalf("still %s", b)
		}
	}
}

// Whichever MegaPie serves the gateway has the agents keep what the Library
// gives them: magpie's memory server, which MegaPie hasn't, goes from Codex.
func TestServingKeepsTheLibraryInTheAgents(t *testing.T) {
	home := here(t, map[string]string{
		".codex/config.toml": "[mcp_servers.mine]\ncommand = \"mine\"\n\n[mcp_servers.magpie-memory]\ncommand = \"magpie\"\nargs = [\"mcp\", \"memory\"]\n",
		".config/megapie/library.json": `{"mcp": [{"name": "magpie-memory", "transport": "stdio", "command": "magpie", "args": ["mcp", "memory"], "agents": ["codex"]}],
			"applied": {"codex": {"mcp": ["magpie-memory"]}}}`,
	})
	s := serve(t, filepath.Join(home, ".codex/config.toml"), func(s string) bool { return !strings.Contains(s, "magpie-memory") })
	if !strings.Contains(s, "[mcp_servers.mine]") {
		t.Errorf("the user's own server went too:\n%s", s)
	}
}

// And its agents follow the models picked on a Remote MegaPie.
func TestServingFollowsTheRemoteMegaPie(t *testing.T) {
	home := here(t, map[string]string{".config/opencode/opencode.json": "{}"})
	var picked atomic.Value
	picked.Store("group/fast")
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != provider.RemoteAgentModelsPath {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(provider.AgentModels{Agents: map[string]map[string]string{"opencode": {"model": picked.Load().(string)}}})
	}))
	defer remote.Close()
	if err := provider.Save(provider.Provider{ID: "office", Name: "Office", Preset: provider.RemoteMagpiePreset, Chat: remote.URL, Key: "k", Models: []string{"group/fast", "group/smart"}}); err != nil {
		t.Fatal(err)
	}
	a, err := agent.Find("opencode")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(home, ".config/opencode/opencode.json")
	if b, _ := os.ReadFile(config); !strings.Contains(string(b), "office/group/fast\"") {
		t.Fatalf("OpenCode isn't on the remote's pick: %s", b)
	}
	picked.Store("group/smart")
	serve(t, config, func(s string) bool {
		m, _, _ := strings.Cut(s[strings.Index(s, `"model"`):], ",")
		return strings.Contains(m, "office/group/smart")
	})
}
