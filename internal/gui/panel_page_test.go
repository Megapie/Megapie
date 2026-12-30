package gui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBrowserStateNamesClients(t *testing.T) {
	home := sandboxHome(t)
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("model = \"gpt-5.4\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	h := Handler(nil, nil)
	read := func(path string) stateJSON {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		var s stateJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil || rec.Code != 200 {
			t.Fatalf("%s: %d, %v", path, rec.Code, err)
		}
		return s
	}
	full := read("/api/state")
	if len(full.Agents) == 0 || !slices.ContainsFunc(full.Clients, func(c clientJSON) bool { return c.ID == "codex" && c.Name != "" && c.Icon != "" }) {
		t.Fatal("missing Codex fixture")
	}
	legacy := read("/api/state?panel=1")
	if len(legacy.Agents) != len(full.Agents) || !slices.Equal(legacy.Clients, full.Clients) || legacy.Settings.Lang != full.Settings.Lang {
		t.Error("the old panel query changed the browser state")
	}
	last := read("/api/state?last=1")
	if !last.Last || len(last.Agents) != len(full.Agents) {
		t.Error("saved state lost the agent list")
	}
}

func TestBrowserPageAssets(t *testing.T) {
	allPageClients(t)
	sandboxHome(t)
	h := Handler(nil, nil)
	get := func(path string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		return rec.Body.String()
	}
	window := get("/")
	if get("/?mode=panel") != window {
		t.Fatal("the old panel link must open the full browser page")
	}
	for _, p := range []string{"plugins/library/entry.js", "plugins/library/client.js", "plugins/library/i18n.js", "plugins/library/library.css",
		"plugins/gateway/settings.js",
		"plugins/gateway/keys.js", "plugins/gateway/client.js", "localgateway.js", "plugins.js", "plugins.css",
		"pluginpages.js", "context.js", "context.css", "plugins/usage/page.js", "plugins/usage/client.js", "plugins/usage/i18n.js",
		"routing/entry.js", "routing/routing.css", "app.js", "usage.js", "start.js"} {
		tag := "=\"" + p + "?v="
		if !strings.Contains(window, tag) {
			t.Errorf("missing browser asset %s", p)
		}
	}
	for _, name := range []string{"routing/client.js", "routing/i18n.js", "plugins/library/client.js", "plugins/library/i18n.js"} {
		if !strings.Contains(window, `<script data-src="`+name+`?v=`) || strings.Contains(window, `<script src="`+name+`?v=`) {
			t.Errorf("expected %s on demand in the window", name)
		}
	}
	if strings.Contains(window, "src=\"panel.js?") {
		t.Error("the browser page loads the retired panel script")
	}
	pageShown = func(id string) bool { return id != "library" && id != "usage" }
	off := get("/")
	for _, dir := range []string{"plugins/library/", "plugins/usage/"} {
		if strings.Contains(off, dir) {
			t.Errorf("the window still offers %s after it was disabled", dir)
		}
	}
	if !strings.Contains(off, `<script src="usage.js?v=`) {
		t.Error("the window lost shared allowances after disabling Usage")
	}
	pageShown = func(string) bool { return true }
	if get("/") != window {
		t.Error("the window lost Library after it was re-enabled")
	}
}
