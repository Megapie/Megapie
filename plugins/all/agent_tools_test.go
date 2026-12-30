package all_test

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/settings"
	_ "github.com/yetone/magpie/internal/settingsmcp"
	"github.com/yetone/magpie/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestLibraryTools(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(settings.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pluginrt.Path(), []byte("preset: all\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := pluginrt.Refresh(); err != nil {
		t.Fatal(err)
	}
	h := gateway.New().Handler()
	call := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	check := func(cmd string, on bool) {
		t.Helper()
		name := "magpie-" + cmd
		w := call("GET", gateway.OwnMCPPath)
		var list struct{ Servers []gateway.OwnMCP }
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatalf("catalog %d %s", w.Code, w.Body)
		}
		listed := false
		for _, v := range list.Servers {
			if v.Name == name {
				listed = true
			}
		}
		if listed != on {
			t.Errorf("%s enabled=%v catalog=%v", name, on, list.Servers)
		}
		items, err := library.MarketServers("")
		if err != nil {
			t.Fatal(err)
		}
		seen := false
		for _, m := range items {
			if m.ID == name {
				seen = true
			}
		}
		if seen != on {
			t.Errorf("%s enabled=%v Discover=%v", name, on, seen)
		}
		w = call("POST", "/mcp/magpie/"+cmd)
		if !on && w.Code != 404 || on && (w.Code != 200 || !strings.Contains(w.Body.String(), `"tools"`)) {
			t.Errorf("%s enabled=%v tools/list got %d", name, on, w.Code)
		}
		if !on {
			if _, err := library.InstallServer(name, nil, []string{}); err == nil {
				t.Errorf("installed %s while off", name)
			}
		}
	}
	for _, cmd := range []string{"artifacts", "sessions", "search", "web-search", "tools", "browser", "image", "vision", "mailbox", "memory"} {
		check(cmd, false)
	}
	check("settings", true)
	for _, id := range []string{"mcp", "library"} {
		if id == "mcp" {
			if err := pluginrt.SetConfig("library", map[string]any{"disabled": "mcp"}); err != nil {
				t.Fatal(err)
			}
		} else if err := pluginrt.Set("library", false); err != nil {
			t.Fatal(err)
		}
		if _, err := pluginrt.Refresh(); err != nil {
			t.Fatal(err)
		}
		if w := call("POST", gateway.SettingsMCPPath); w.Code != 404 {
			t.Fatalf("%s off: settings returned %d", id, w.Code)
		}
		if w := call("GET", gateway.OwnMCPPath); w.Code != 404 {
			t.Fatalf("%s off: catalog returned %d", id, w.Code)
		}
		if items, err := library.MarketServers(""); err != nil {
			t.Fatal(err)
		} else {
			for _, item := range items {
				if item.ID == "magpie-settings" {
					t.Fatalf("%s off: settings still offered", id)
				}
			}
		}
		if id == "mcp" {
			if err := pluginrt.SetConfig("library", map[string]any{"disabled": ""}); err != nil {
				t.Fatal(err)
			}
		} else if err := pluginrt.Set("library", true); err != nil {
			t.Fatal(err)
		}
		if _, err := pluginrt.Refresh(); err != nil {
			t.Fatal(err)
		}
		check("settings", true)
	}
	for _, path := range []string{"/v1/images/generations", "/v1/videos", "/v1/audio/speech"} {
		r := httptest.NewRequest("POST", path, strings.NewReader(`{"prompt":"test","input":"test","voice":"nova"}`))
		r.Header.Set("Content-Type", "application/json")
		r.RemoteAddr = "127.0.0.1:1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "model is required") {
			t.Errorf("%s got %d %s", path, w.Code, w.Body)
		}
	}
}
