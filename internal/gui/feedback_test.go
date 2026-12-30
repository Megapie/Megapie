package gui

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRemovedPromotionEndpoints(t *testing.T) {
	sandboxHome(t)
	h := webPageHandler(t, webHost{}, nil)
	for method, path := range map[string]string{"GET": "/api/feedback", "POST": "/api/partner"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
	}
}
