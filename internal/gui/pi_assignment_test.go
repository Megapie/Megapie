package gui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRemovedPiAssignmentActions(t *testing.T) {
	sandboxHome(t)
	mux := http.NewServeMux()
	providerRoutes(mux, &importWindows{})
	for _, path := range []string{"login/pi", "login/pi-off", "provider/piautoswitch", "provider/pipool"} {
		w := httptest.NewRecorder()
		body := strings.NewReader(`{"agent":"codex","id":"codex","user":"sample@example.org"}`)
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/"+path, body))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s returned %d %s", path, w.Code, w.Body)
		}
	}
}
