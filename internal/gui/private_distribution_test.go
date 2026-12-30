package gui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPrivateBuildDistributionRoutes(t *testing.T) {
	sandboxHome(t)
	h := Handler(nil, nil)
	for _, route := range []string{"GET /api/davsync", "POST /api/davsync/now", "POST /api/update/check", "POST /api/update/install", "POST /api/settings/update-mirror", "POST /api/settings/update-hook", "POST /api/settings/update-skip", "GET /api/whatsnew"} {
		verb, path, _ := strings.Cut(route, " ")
		r := httptest.NewRequest(verb, path, strings.NewReader("{}"))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s returned %d, want 404", route, w.Code)
		}
	}
	for _, path := range []string{"/api/autobackup", "/api/update"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusOK {
			t.Errorf("GET %s returned %d, want 200", path, w.Code)
		}
	}
}
