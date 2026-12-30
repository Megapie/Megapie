package gui

import (
	"net/http/httptest"
	"testing"
)

// Only loading the page starts the history warm-up.
func TestWarmsSessions(t *testing.T) {
	for _, c := range []struct {
		method, url string
		want        bool
	}{
		{"GET", "/?theme=dark", true},
		{"GET", "/", true},
		{"GET", "/index.html", true},
		{"GET", "/?mode=panel&theme=dark", true},
		{"GET", "/app.js", false},
		{"HEAD", "/", false},
	} {
		r := httptest.NewRequest(c.method, c.url, nil)
		if got := warmsSessions(r); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.method, c.url, got, c.want)
		}
	}
}
