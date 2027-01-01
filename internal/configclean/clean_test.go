package configclean

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
	_ "github.com/yetone/magpie/plugins/all"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestCleanOldConfig(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	dir := settings.Dir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("plugins.yml", `preset: essentials
settled: 1
plugins:
  - id: obsolete
    enabled: true
  - id: gateway
    enabled: true
    config: {callsPage: 13, removed: 1}
  - id: library
    enabled: false
  - id: sessions
    enabled: true
  - id: usage
    enabled: invalid
`)
	write("caller-keys.json", `[{"id":"keep","redact":"on","skydiveMinutes":3}]`)
	write("providers.json", `{"providers":[{"id":"keep","searches":true}],"searches":[{"vendor":"gone"}]}`)
	if err := Run(); err != nil {
		t.Fatal(err)
	}
	f, _, err := pluginrt.Load()
	if err != nil || f.Preset != "essentials" || len(f.Plugins) != 3 || f.Plugins[2].ID != "usage" || f.Plugins[2].Enabled != nil || f.Plugins[0].ID != "gateway" || len(f.Plugins[0].Config) != 0 || f.Plugins[1].ID != "library" || f.Plugins[1].Enabled == nil || *f.Plugins[1].Enabled {
		t.Fatalf("plugins: %+v %v", f, err)
	}
	for _, name := range []string{"caller-keys.json", "providers.json"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !strings.Contains(string(b), "keep") || strings.Contains(string(b), "redact") || strings.Contains(string(b), "skydiveMinutes") || strings.Contains(string(b), "gone") {
			t.Fatalf("%s: %s %v", name, b, err)
		}
		if name == "providers.json" {
			var data struct {
				Providers []struct{ Searches bool }
				Searches  json.RawMessage
			}
			if err := json.Unmarshal(b, &data); err != nil || len(data.Providers) != 1 || !data.Providers[0].Searches || data.Searches != nil {
				t.Fatalf("wrong provider fields after startup cleanup: %s (%v)", b, err)
			}
		}
	}
}

func TestKeepUnrelatedPlugins(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	dir := settings.Dir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	mw := filepath.Join(home, "local.middleware.js")
	if err := os.WriteFile(mw, []byte("export default {}"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "plugins.json")
	if err := os.WriteFile(path, []byte(`{"plugins":[{"spec":"missing-provider"},{"spec":"`+filepath.ToSlash(mw)+`"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Run(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), "missing-provider") || strings.Contains(string(b), "local.middleware.js") {
		t.Fatalf("plugins: %s %v", b, err)
	}
}

func TestCleanRetiredTools(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", home)
	if err := os.MkdirAll(settings.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(settings.Dir(), "library.json")
	if err := os.WriteFile(path, []byte(`{"mcp":[
 {"name":"drawing","command":"magpie","args":["mcp","image"]},
 {"name":"seeing","url":"http://localhost:3425/mcp/magpie/vision"},
 {"name":"notes","command":"/opt/bin/magpie","args":["mcp","memory"]},
 {"name":"letters","command":"magpie.exe","args":["mcp","mailbox"]},
 {"name":"magpie-settings","command":"magpie","args":["mcp","settings"]},
 {"name":"magpie-memory","command":"custom","args":["mcp","memory"]},
 {"name":"remote","url":"https://other.example/mcp/magpie/image"}
 ],"other":"untouched"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Run(); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var lib struct {
			MCP   []struct{ Name string }
			Other string
		}
		if err := json.Unmarshal(b, &lib); err != nil {
			t.Fatal(err)
		}
		if len(lib.MCP) != 3 || lib.MCP[0].Name != "magpie-settings" || lib.MCP[1].Name != "magpie-memory" || lib.MCP[2].Name != "remote" || lib.Other != "untouched" {
			t.Fatalf("remaining library %s", b)
		}
	}
}

func TestCleanRetiredLibrarySections(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", home)
	if err := os.MkdirAll(settings.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(settings.Dir(), "library.json")
	const input = `{"env":[],"memory":{},"hooks":[],"subagents":[],"commands":[],"rules":[],"bili":{},"rtk":{},"ctxmode":{},
	"instructions":{"noMemory":true,"sets":[{"subs":["keep"]}]},"mcp":[{"name":"local","env":{"TOKEN":"keep"}}],
	"projects":[{"dir":"keep","hooks":{},"subagents":{},"hookRecs":{},"agentFiles":[]}],
	"plugins":[{"name":"keep","hooks":[],"commands":[],"subagents":[]}],
	"applied":{"codex":{"hooks":[],"env":[],"subagents":[],"commands":[],"rules":[],"toolRules":["keep"]}}}`
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pluginrt.Path(), []byte("plugins:\n- id: library\n  enabled: true\n  config:\n    disabled: mcp,hooks,subagents,rules,env,commands,rtk,bili,ctxmode,memory,plugins\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Run(); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		compact, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if string(compact) != `{"applied":{"codex":{"toolRules":["keep"]}},"instructions":{"sets":[{"subs":["keep"]}]},"mcp":[{"env":{"TOKEN":"keep"},"name":"local"}],"plugins":[{"name":"keep"}],"projects":[{"dir":"keep"}]}` {
			t.Errorf("library after cleanup %s", compact)
		}
		f, _, err := pluginrt.Load()
		if err != nil || len(f.Plugins) != 1 || f.Plugins[0].Config["disabled"] != "mcp,plugins" {
			t.Fatalf("switches after cleanup %+v, %v", f, err)
		}
	}
}

func TestStartupNamesBrokenSettings(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", home)
	if err := os.MkdirAll(settings.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	path := settings.Path()
	for _, bad := range []string{"{", "null"} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if err := Run(); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("startup error for %q did not identify %s: %v", bad, path, err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != bad {
			t.Fatalf("settings changed to %q: %v", data, err)
		}
	}
}
