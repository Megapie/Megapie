package gui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/library/sections"
	"github.com/yetone/magpie/internal/libshare"
	"github.com/yetone/magpie/internal/pluginrt"
)

func TestDiscoverWithoutLibrary(t *testing.T) {
	h := builtinHome(t)
	defer pluginrt.Set("library", true)
	if rec := postBuiltin(h, `{"id":"library","on":false}`); rec.Code != 200 {
		t.Errorf("switch off: %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/api/library", "/api/library/market/servers", "/api/library/market/skills", "/plugins/library/client.js"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 {
			t.Errorf("GET %s returned %d", path, w.Code)
		}
	}
	for _, path := range []string{"/api/memory/digest", "/api/memory/skill", "/api/settings/codex-draw", "/api/library/servers/on"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != 404 && w.Code != 405 {
			t.Errorf("POST %s accepted by handler (%d)", path, w.Code)
		}
	}
	checkHubOff(t, gateway.New().Handler())
}
func checkHubOff(t *testing.T, h http.Handler) {
	t.Helper()
	for _, path := range []string{gateway.HubMCPAll, gateway.HubMCPPath + "codex", "/mcp/run/demo", "/mcp/demo"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != 404 {
			t.Errorf("disabled %s returned %d", path, w.Code)
		}
	}
}
func TestLibraryIndependentSwitches(t *testing.T) {
	h := builtinHome(t)
	g := gateway.New().Handler()
	for _, tc := range []struct {
		body    string
		visible bool
		blocked string
	}{
		{`{"id":"library","on":true}`, true, ""},
		{`{"id":"library","config":{"disabled":"mcp"}}`, true, "servers/on"},
		{`{"id":"library","config":{"disabled":"instructions,skills"}}`, true, "instructions/save"},
		{`{"id":"library","config":{"disabled":"skills"}}`, true, "market/about"},
		{`{"id":"library","on":false}`, false, "skills/on"},
		{`{"id":"library","on":true}`, true, "skills/on"},
	} {
		if rec := postBuiltin(h, tc.body); rec.Code != 200 {
			t.Fatalf("%s: %d %s", tc.body, rec.Code, rec.Body.String())
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if strings.Contains(w.Body.String(), "plugins/library/client.js") != tc.visible {
			t.Errorf("%s: client asset visibility", tc.body)
		}
		if !tc.visible || tc.blocked == "servers/on" {
			checkHubOff(t, g)
		}
		if tc.blocked != "" {
			w = httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("POST", "/api/library/"+tc.blocked, strings.NewReader("{}")))
			if w.Code != 404 {
				t.Errorf("%s: %s returned %d", tc.body, tc.blocked, w.Code)
			}
		}
	}
}

func TestDiscoverLibraryMarkets(t *testing.T) {
	h := builtinHome(t)
	if rec := postBuiltin(h, `{"id":"library","on":true}`); rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"items":[{"title":"` + r.URL.Path + `"}]}`))
	}))
	defer site.Close()
	was := libshare.Site
	libshare.Site = func() string { return site.URL }
	defer func() { libshare.Site = was }()
	for _, off := range []string{"rules", "instructions", "instructions,rules", ""} {
		if rec := postBuiltin(h, `{"id":"library","config":{"disabled":"`+off+`"}}`); rec.Code != 200 {
			t.Fatal(rec.Body.String())
		}
		for _, kind := range []string{"rules", "instructions"} {
			for _, action := range []string{"list", "get", "like", "public", "publish", "unpublish"} {
				blocked := kind == "rules" || strings.Contains(off, kind)
				if action != "list" && !blocked {
					continue
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("POST", "/api/library/share/"+action, strings.NewReader(`{"kind":"`+kind+`"}`)))
				if blocked {
					if w.Code != 404 {
						t.Errorf("%s off: %s %s returned %d", off, kind, action, w.Code)
					}
				} else if w.Code != 200 || !strings.Contains(w.Body.String(), "/api/library/"+kind) {
					t.Errorf("%s off: %s returned %d %s", off, kind, w.Code, w.Body.String())
				}
			}
		}
	}
}

func TestFirstLibrarySections(t *testing.T) {
	h := builtinHome(t)
	if _, err := pluginrt.Settle(); err != nil {
		t.Fatal(err)
	}
	if sections.On("") {
		t.Fatal("Library should be optional on first start")
	}
	if rec := postBuiltin(h, `{"id":"library","on":true}`); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	for _, part := range []string{"instructions", "mcp", "skills", "memory", "rules", "plugins", "commands", "hooks", "subagents", "env", "pi", "omp", "bili", "ctxmode", "rtk"} {
		want := part == "instructions" || part == "skills" || part == "mcp"
		if sections.On(part) != want {
			t.Errorf("first enable: %s should be %v", part, want)
		}
	}
	if rec := postBuiltin(h, `{"id":"library","config":{"disabled":"mcp"}}`); rec.Code != 200 {
		t.Fatal(rec.Body)
	}
	if _, err := pluginrt.Settle(); err != nil {
		t.Fatal(err)
	}
	if sections.On("mcp") || sections.On("rules") || !sections.On("skills") || !sections.On("instructions") {
		t.Fatal("existing choices overwritten")
	}
}
