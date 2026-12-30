//go:build dev

package gui

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// A backend restart cuts off a read in flight: the shell asks the backend
// that comes up again, and the page gets its answer, not a 502. A write
// still fails, since it may have landed.
func TestDevShellRetriesCutRead(t *testing.T) {
	var n atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 || r.Method == http.MethodPost {
			// the old backend going away mid-request
			c, _, _ := rw.(http.Hijacker).Hijack()
			c.Close()
			return
		}
		io.WriteString(rw, `{"ok":true}`)
	}))
	defer backend.Close()
	t.Setenv("MAGPIE_DEV_ROLE", "shell")
	t.Setenv("MAGPIE_DEV_BACKEND", strings.TrimPrefix(backend.URL, "http://"))
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	t.Setenv("MAGPIE_DEV_CONTROL", l.Addr().String())
	l.Close()
	shell := devShell(webHost{})
	rec := httptest.NewRecorder()
	shell.ServeHTTP(rec, httptest.NewRequest("GET", "/api/usage", nil))
	if rec.Code != 200 || rec.Body.String() != `{"ok":true}` || n.Load() != 2 {
		t.Fatalf("read: %d %q after %d tries", rec.Code, rec.Body, n.Load())
	}
	rec = httptest.NewRecorder()
	shell.ServeHTTP(rec, httptest.NewRequest("POST", "/api/settings", strings.NewReader("{}")))
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("write: %d", rec.Code)
	}
}

func TestDevShellOwnsBrowserSettings(t *testing.T) {
	onePortHome(t)
	prev := appPageServer
	appPageServer = &appPage{}
	t.Cleanup(func() { appPageServer.close(); appPageServer = prev })
	backend := httptest.NewServer(devPages(webHost{}))
	defer backend.Close()
	t.Setenv("MAGPIE_DEV_ROLE", "shell")
	t.Setenv("MAGPIE_DEV_BACKEND", strings.TrimPrefix(backend.URL, "http://"))
	t.Setenv("MAGPIE_DEV_CONTROL", "127.0.0.1:0")
	d := StartDesktop(webHost{})
	open, err := d.StartBrowser()
	if err != nil {
		t.Fatal(err)
	}
	link, err := open("/?view=settings")
	if err != nil {
		t.Fatal(err)
	}
	post := httptest.NewRecorder()
	d.Tab.ServeHTTP(post, httptest.NewRequest("POST", "/api/web-page", strings.NewReader(`{"mode":"local"}`)))
	var s appPageJSON
	if err := json.Unmarshal(post.Body.Bytes(), &s); err != nil || !s.Serving || !strings.HasPrefix(s.Link, strings.Split(link, "?")[0]) {
		t.Fatal("the dev shell should share its current browser listener")
	}
	for _, tc := range []struct {
		link    string
		desktop bool
	}{{link, true}, {s.Link, false}} {
		jar, _ := cookiejar.New(nil)
		client := &http.Client{Jar: jar}
		resp, err := client.Get(tc.link)
		if err != nil {
			t.Fatal("dev tab did not open")
		}
		resp.Body.Close()
		resp, err = client.Get("http://" + resp.Request.URL.Host + "/boot.js")
		if err != nil {
			t.Fatal(err)
		}
		boot, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || !strings.Contains(string(boot), `"web":true`) || strings.Contains(string(boot), `"desktop":true`) != tc.desktop {
			t.Fatalf("wrong dev tab, want desktop=%v", tc.desktop)
		}
	}
}
