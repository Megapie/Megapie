package gui

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/pluginrt"
)

func TestNoExtensionRoutes(t *testing.T) {
	h := builtinHome(t)
	if err := pluginrt.Set("library", true); err != nil {
		t.Fatal(err)
	}
	if err := pluginrt.Set("gateway", true); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/api/library/browser", "/api/library/browser/setup", "/api/library/browser/drag", "/api/library/browser/extension"} {
		for _, m := range []string{"GET", "POST"} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(m, p, strings.NewReader("{}")))
			if w.Code != 404 {
				t.Errorf("%s %s: %d", m, p, w.Code)
			}
		}
	}
	gw := gateway.New().Handler()
	for _, api := range []string{"/api/settings", "/api/caller-keys"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", api, nil))
		if w.Code != 200 {
			t.Fatalf("management API %s: %d", api, w.Code)
		}
	}
	for _, p := range []string{"/v1/magpie/browser", "/v1/magpie/browser/extension", "/mcp/magpie/browser"} {
		w := httptest.NewRecorder()
		method := "GET"
		if strings.HasPrefix(p, "/mcp/") {
			method = "POST"
		}
		r := httptest.NewRequest(method, p, strings.NewReader("{}"))
		r.RemoteAddr = "127.0.0.1:3419"
		gw.ServeHTTP(w, r)
		if w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
}
