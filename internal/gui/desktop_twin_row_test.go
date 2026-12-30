package gui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/desktopdir"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func TestClaudeMagpieRowsAfterUseClaudeMagpie(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	old := desktopdir.OS
	desktopdir.OS = "darwin"
	t.Cleanup(func() { desktopdir.OS = old })
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	// the user's own Desktop, signed in with Anthropic: Claude.app installed
	// (a Mac's Desktop is listed only while it is) and its folder
	installedApp(t, home, "Claude.app", "com.anthropic.claudefordesktop")
	own := filepath.Join(home, "Library", "Application Support", "Claude")
	os.MkdirAll(own, 0o755)
	ownCfg := filepath.Join(own, "claude_desktop_config.json")
	os.WriteFile(ownCfg, []byte(`{"mcpServers":{}}`+"\n"), 0o600)
	// Claude MegaPie as SetDesktopIsolated leaves it: on, its folder and its
	// Code tab's Claude Code folder made
	iso := desktopdir.Isolated("darwin", home)
	os.MkdirAll(iso, 0o755)
	code := filepath.Join(home, ".claude-magpie-desktop")
	os.MkdirAll(code, 0o700)
	os.WriteFile(filepath.Join(code, "settings.json"), []byte("{}\n"), 0o600)

	work := filepath.Join(home, ".claude-work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "settings.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := Handler(nil, nil)
	call := func(path, body string) stateJSON {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		if rec.Code != 200 {
			t.Fatalf("%s %d %s", path, rec.Code, rec.Body)
		}
		var s stateJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		for _, a := range s.Agents {
			if a.ID == "claude#magpie-desktop" {
				t.Fatalf("%s: Code tab offered as a separate agent", path)
			}
		}
		return s
	}
	row := func(s stateJSON, id string) agentJSON {
		t.Helper()
		for _, a := range s.Agents {
			if a.ID == id {
				return a
			}
		}
		t.Fatalf("no %s in %+v", id, s.Agents)
		return agentJSON{}
	}

	if a := row(call("/api/state", ""), "claude-desktop"); a.Name != "Claude Desktop" || a.Isolated == nil || a.Isolated.On {
		t.Fatalf("Claude MegaPie off: %q %+v", a.Name, a.Isolated)
	}
	s := settings.Load()
	s.DesktopIsolated, s.DesktopIsolatedClaude = true, true
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	st := call("/api/state", "")
	if a := row(st, "claude-desktop"); a.Name != "Claude MegaPie" || a.Wired {
		t.Fatalf("Claude MegaPie on: %q wired %v", a.Name, a.Wired)
	}
	row(st, "claude#work")
	ownWas, _ := os.ReadFile(ownCfg)

	st = call("/api/agents/connect/claude-desktop", "{}")
	if a := row(st, "claude-desktop"); a.Name != "Claude MegaPie" || !a.Wired {
		t.Fatalf("connected: %q wired %v", a.Name, a.Wired)
	}
	row(st, "claude#work")
	const id = "claude#magpie-desktop"
	path := filepath.Join(code, "settings.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for url, body := range map[string]string{
		"/api/agents/connect/claude%23magpie-desktop": "{}",
		"/api/set": `{"agent":"claude#magpie-desktop","field":"model","value":"relay/m1"}`,
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", url, strings.NewReader(body)))
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "Claude MegaPie") {
			t.Fatalf("%s: stale manual action returned %d", url, rec.Code)
		}
	}
	if after, err := os.ReadFile(path); err != nil || string(before) != string(after) {
		t.Fatalf("manual action changed the Code tab config: %v", err)
	}
	// Simulate a direct connection made by an older release.
	folder, err := agent.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := folder.Connect(); err != nil {
		t.Fatal(err)
	}
	st = call("/api/state", "")
	if a := row(st, "claude-desktop"); a.DirectCode == nil || a.DirectCode.ID != id {
		t.Fatal("the desktop must offer to disconnect the old folder connection")
	}
	if !folder.Wired() {
		t.Fatal("loading the Agents page disconnected an existing config")
	}
	st = call("/api/agents/disconnect/claude%23magpie-desktop", "{}")
	if a := row(st, "claude-desktop"); folder.Wired() || !a.Wired || a.DirectCode != nil {
		t.Fatal("disconnecting the old folder connection must leave the desktop connected")
	}
	if b, _ := os.ReadFile(ownCfg); string(b) != string(ownWas) {
		t.Fatalf("the user's own Desktop changed:\n%s\nwas:\n%s", b, ownWas)
	}
	if _, err := os.Stat(filepath.Join(home, "Library", "Application Support", "Claude-3p")); err == nil {
		t.Fatal("the user's own Desktop's Claude-3p made")
	}
}
