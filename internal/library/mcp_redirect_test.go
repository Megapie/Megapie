package library

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestMCPRedirectWithHeaders(t *testing.T) {
	var reached atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1); w.WriteHeader(http.StatusNoContent) }))
	defer other.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/local":
			http.Redirect(w, r, "/ok", 307)
		case "/ok":
			if r.Header.Get("X-Team-Key") != "only-for-first" {
				t.Error("same-origin key lost")
			}
			w.WriteHeader(204)
		default:
			http.Redirect(w, r, other.URL, 307)
		}
	}))
	defer first.Close()
	for _, tc := range []struct {
		path   string
		key    bool
		status int
		visits int32
	}{{"/away", true, 307, 0}, {"/away", false, 204, 1}, {"/local", true, 204, 0}} {
		before := reached.Load()
		s := &Server{Name: "example", Transport: "http", URL: first.URL + tc.path}
		if tc.key {
			s.Headers = map[string]string{"X-Team-Key": "only-for-first"}
		}
		c, bad := newHTTPSession(t.Context(), s)
		if bad != nil {
			t.Fatal(bad)
		}
		res, err := c.post(t.Context(), "", []byte(`{"jsonrpc":"2.0","method":"tools/list","id":1}`))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if n := reached.Load() - before; n != tc.visits || res.StatusCode != tc.status {
			t.Errorf("%s key=%t: other origin saw %d requests, got HTTP %d", tc.path, tc.key, n, res.StatusCode)
		}
	}
}
