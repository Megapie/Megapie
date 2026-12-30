package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNoPasswordEnrollment(t *testing.T) {
	fresh(t)
	h := New().Handler()
	for _, tc := range []struct{ method, path string }{
		{"GET", "/join"}, {"GET", "/v1/magpie/join"}, {"POST", "/v1/magpie/join"}, {"GET", "/me"},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}"))
		r.RemoteAddr = "127.0.0.1:49821"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if tc.path == "/me" {
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `id="signin"`) || strings.Contains(w.Body.String(), "joinForm") || strings.Contains(w.Body.String(), "/v1/magpie/join") {
				t.Errorf("key page: %d, must offer key sign in alone", w.Code)
			}
		} else if w.Code != http.StatusNotFound {
			t.Errorf("%s %s returned %d", tc.method, tc.path, w.Code)
		}
	}
}
