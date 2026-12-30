package gui

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRetiredAppearanceEndpoints(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MAGPIE_NAME", "retired-name")
	srv := Handler(nil, nil)
	for _, u := range []string{"/api/omarchy", "/api/omarchy/widget", "/vendor/mermaid/mermaid.min.js", "/boot.js"} {
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, httptest.NewRequest("GET", u, nil))
		if u == "/boot.js" {
			if w.Code != 200 || strings.Contains(w.Body.String(), "retired-name") {
				t.Errorf("boot returned %d or exposed the old name", w.Code)
			}
		} else if w.Code != 404 {
			t.Errorf("%s returned %d", u, w.Code)
		}
	}
}
