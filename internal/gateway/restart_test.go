package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRemovedUpdateEndpoints(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	_, secrets := newCaller(t, "Page")
	srv := New()
	call := func(path string, guarded bool, remote, host string, hdr ...string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", path, strings.NewReader(`{"version":"v0.1.9999"}`))
		r.RemoteAddr = remote
		r.Host = host
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h := srv.Handler()
		if guarded {
			h = lanGuard(h)
		}
		h.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/v1/magpie/restart", "/v1/magpie/update", "/v1/magpie/update-push"} {
		for _, guarded := range []bool{true, false} {
			if w := call(path, guarded, "127.0.0.1:3426", "localhost"); w.Code != http.StatusNotFound {
				t.Errorf("%s (lanGuard %v) local status %d, want 404", path, guarded, w.Code)
			}
			for _, c := range profileCallersRefused(secrets[0]) {
				w := call(path, guarded, c.remote, c.host, c.hdr...)
				switch w.Code {
				case http.StatusNotFound, http.StatusForbidden, http.StatusUnauthorized:
				default:
					t.Errorf("%s %s (lanGuard %v): %d %q", path, c.name, guarded, w.Code, w.Body.String())
				}
			}
		}
	}
}
