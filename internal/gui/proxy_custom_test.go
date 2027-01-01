package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

func TestProxyOnlySystemAndDirect(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	srv := Handler(nil, nil)
	post := func(body string) map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/settings", strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:50000"
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, mode := range []string{"direct", ""} {
		out := post(`{"theme":"dark","lang":"en","proxy":"` + mode + `","proxyCustom":"http://legacy.invalid","pluginProxy":"direct","proxies":[{"id":"old"}]}`)
		if s := settings.Load(); s.Proxy != mode {
			t.Fatalf("proxy %q, want %q", s.Proxy, mode)
		}
		for _, key := range []string{"proxyCustom", "pluginProxy", "proxies"} {
			if _, ok := out[key]; ok {
				t.Errorf("exposed old field %s", key)
			}
		}
	}
	post(`{"proxy":"direct"}`)
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/settings", strings.NewReader(`{"proxy":"http://u:proxy-secret@127.0.0.1:8080"}`))
	r.RemoteAddr = "127.0.0.1:50000"
	srv.ServeHTTP(rec, r)
	if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "proxy-secret") || settings.Load().Proxy != "direct" {
		t.Fatalf("invalid proxy: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/proxies/save", "/api/proxies/test"} {
		out := httptest.NewRecorder()
		srv.ServeHTTP(out, httptest.NewRequest("POST", path, strings.NewReader("{}")))
		if out.Code != http.StatusNotFound && out.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s still answered with %d", path, out.Code)
		}
	}
}
