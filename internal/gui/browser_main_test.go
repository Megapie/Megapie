package gui

import (
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/gui/web"
	"github.com/yetone/magpie/internal/provider"
)

func TestBrowserMain(t *testing.T) {
	page := webPageHandler(t, desktopTab{webHost{}}, nil)
	p := &appPage{}
	if err := p.start(page, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	open := func(path string) string {
		t.Helper()
		u, err := p.link(path)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	first := open("/?view=routing&req=42")
	u, err := url.Parse(first)
	if err != nil || u.Hostname() != "127.0.0.1" {
		t.Fatal("expected a loopback address")
	}
	base := "http://" + u.Host
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	get := func(c *http.Client, path string, code int) string {
		t.Helper()
		r, e := c.Get(path)
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		if r.StatusCode != code {
			t.Fatalf("%s: got %d, want %d", r.Request.URL.Path, r.StatusCode, code)
		}
		body, e := io.ReadAll(r.Body)
		if e != nil {
			t.Fatal(e)
		}
		return string(body)
	}
	get(client, base+"/api/web-page", 401)
	get(client, base+"/manifest.json", 200)
	get(client, base+"/boot.js", 401)
	key := u.Query().Get("k")
	if web.CheckKey(key) != nil || u.Path != "/" || u.Query().Get("view") != "routing" || u.Query().Get("req") != "42" {
		t.Fatal("the tray should use the web login link with its destination")
	}

	for _, path := range []string{"/?view=routing&req=42", "/?ask=quit", "/?view=providers&import=test"} {
		link := first
		if path != "/?view=routing&req=42" {
			link = open(path)
		}
		r, e := client.Get(link)
		if e != nil {
			t.Fatal(e)
		}
		r.Body.Close()
		want, _ := url.Parse(base + path)
		if r.StatusCode != 200 || r.Request.URL.Host != u.Host || r.Request.URL.Path != "/" || r.Request.URL.Query().Encode() != want.Query().Encode() {
			t.Errorf("did not open %s at its clean address, status %d", path, r.StatusCode)
		}
		got, err := url.Parse(link)
		if err != nil || got.Query().Get("k") != key {
			t.Error("tray key changed within a run")
		}
	}
	boot := get(client, base+"/boot.js", 200)
	for _, want := range []string{`"web":true`, `"desktop":true`} {
		if !strings.Contains(boot, want) {
			t.Errorf("missing %s", want)
		}
	}
	get(client, base+"/api/web-page", 200)
	for _, h := range []string{"Origin", "Host", "Sec-Fetch-Site"} {
		req, _ := http.NewRequest("GET", base+"/api/web-page", nil)
		switch h {
		case "Host":
			req.Host = "other.invalid"
		case "Origin":
			req.Header.Set(h, "http://127.0.0.1:1")
		default:
			req.Header.Set(h, "same-site")
		}
		r, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		r.Body.Close()
		if r.StatusCode != 403 {
			t.Errorf("%s: %d", h, r.StatusCode)
		}
	}
	p.close()
	if _, err := p.link("/?view=settings"); err != http.ErrServerClosed {
		t.Fatalf("desktop link after shutdown: %v", err)
	}
	if r, e := client.Get(base + "/boot.js"); e == nil {
		r.Body.Close()
		t.Fatal("still listening after shutdown")
	}
}

func TestBrowserMainPreservesHost(t *testing.T) {
	// Opening the browser after a pause must not re-register a stopped gateway.
	was := served.Swap(nil)
	t.Cleanup(func() { served.Store(was) })
	ran := fakeUninstall(t, "")
	asked := make(chan struct{}, 1)
	quits := 0
	host := askingHost{webHost{func() { quits++ }}, asked}
	page := webPageHandler(t, desktopTab{host}, &gateway.Server{})
	if served.Load() != nil {
		t.Error("opening the browser brought back the paused gateway")
	}
	for _, path := range []string{"/api/uninstall", "/api/uninstall/finish"} {
		if r := postTo(page, path); r.Code != http.StatusForbidden {
			t.Errorf("%s returned %d", path, r.Code)
		}
	}
	if len(*ran) != 0 {
		t.Errorf("uninstall ran in the browser: %v", *ran)
	}
	if r := postTo(page, "/api/window/titlebar"); r.Code != http.StatusNotFound {
		t.Fatalf("obsolete native title bar action returned %d", r.Code)
	}
	if r := postTo(page, "/api/window/quit"); r.Code != http.StatusNoContent {
		t.Fatalf("quit status %d", r.Code)
	}
	select {
	case <-asked:
	case <-time.After(2 * time.Second):
		t.Fatal("quit bypassed the desktop confirmation")
	}
	if quits != 0 {
		t.Fatal("quit before the user confirmed")
	}
	postTo(page, "/api/window/quit?now=1")
	if quits != 1 {
		t.Fatalf("confirmed quit count %d", quits)
	}
}

func TestBrowserMainSignIn(t *testing.T) {
	sandboxHome(t)
	desktop := &opens{}
	const link = "https://example.invalid/sign-in"
	got := openSignIn(desktopTab{desktop}, provider.SignInState{URL: link}, false)
	if got.URL != link || got.LinkOnly || got.OpenError != "" || len(desktop.links) != 0 {
		t.Fatalf("the page opens the sign-in link itself, system also opened %v, response %+v", desktop.links, got)
	}
}

func TestOnlyTrayCanOpenBlockedSignIn(t *testing.T) {
	sandboxHome(t)
	owner := &opens{}
	const link = "https://example.invalid/authorize"
	for _, w := range []Windows{webHost{}, appWebHost{app: owner}, desktopTab{owner}} {
		page := webPageHandler(t, w, nil)
		rec := httptest.NewRecorder()
		page.ServeHTTP(rec, httptest.NewRequest("POST", "/api/open", strings.NewReader(`{"url":"`+link+`","signIn":true}`)))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("%T: %d", w, rec.Code)
		}
		if _, ok := w.(desktopTab); !ok && len(owner.links) != 0 {
			t.Fatalf("%T opened a page on the app's computer", w)
		}
	}
	if len(owner.links) != 1 || owner.links[0] != link {
		t.Fatalf("tray did not open the blocked page exactly once: %v", owner.links)
	}
}

func TestOpeningPagesDoesNotClaimGateway(t *testing.T) {
	onePortHome(t)
	was := served.Swap(nil)
	t.Cleanup(func() { served.Store(was) })
	stale := gateway.New()
	for _, w := range []Windows{appWebHost{}, desktopTab{}, nil} {
		Handler(w, stale)
		if ServedGateway() != nil {
			t.Fatalf("opening %T claimed the paused gateway", w)
		}
	}
}

func TestTrayKeyNeedsADirectLocalRequest(t *testing.T) {
	onePortHome(t)
	p := &appPage{}
	t.Cleanup(p.close)
	port := freePort(t)
	addr := "127.0.0.1:" + strconv.Itoa(port)
	if err := saveAppPage(appPageConf{Mode: "lan", Port: port, Key: web.NewKey()}); err != nil {
		t.Fatal(err)
	}
	if err := p.start(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }), webHost{}); err != nil {
		t.Fatal(err)
	}
	link, err := p.link("/?view=providers")
	if err != nil {
		t.Fatal(err)
	}
	const local = "127.0.0.1:51134"
	const remote = "192.0.2.3:51134"
	request := func(target, from, via string, c *http.Cookie, want int) *http.Response {
		t.Helper()
		r := httptest.NewRequest("GET", target, nil)
		r.RemoteAddr = from
		if via != "" {
			r.Header.Set(via, "192.0.2.3")
		}
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("from %s via %q: got %d, want %d", from, via, w.Code, want)
		}
		return w.Result()
	}
	request(link, remote, "", nil, 403)
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Real-IP", "X-Forwarded-Host"} {
		request(link, local, h, nil, 403)
	}
	opened := request(link, local, "", nil, 303)
	if opened.Header.Get("Location") != "/?view=providers" || opened.Header.Get("Referrer-Policy") != "no-referrer" || opened.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("tray key was not exchanged for a private redirect")
	}
	cookies := opened.Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatal("expected the web login cookie")
	}
	session := cookies[0]
	api := "http://" + addr + "/api/web-page"
	request(api, remote, "", session, 403)
	request(api, local, "Forwarded", session, 403)
	request(api, local, "", session, 204)
	request(link, local, "", nil, 303)
}

func TestDesktopBusyPort(t *testing.T) {
	for _, mode := range []string{"", "local", "lan"} {
		t.Run("scope="+mode, func(t *testing.T) {
			onePortHome(t)
			hold, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer hold.Close()
			port := hold.Addr().(*net.TCPAddr).Port
			saved := appPageConf{Mode: mode, Port: port, Key: web.NewKey()}
			if err := saveAppPage(saved); err != nil {
				t.Fatal(err)
			}
			p := &appPage{}
			prev := appPageServer
			appPageServer = p
			t.Cleanup(func() { p.close(); appPageServer = prev })
			host := webHost{}
			if err := p.start(Handler(desktopTab{host}, nil), host); err != nil {
				t.Fatal(err)
			}
			link, err := p.link("/?view=settings")
			u, parseErr := url.Parse(link)
			if err != nil || parseErr != nil || u.Hostname() != "127.0.0.1" || u.Host == hold.Addr().String() {
				t.Fatal("the tray must open on a free loopback port")
			}
			jar, _ := cookiejar.New(nil)
			client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
			res, err := client.Get(link)
			if err != nil {
				t.Fatal("tray sign-in failed")
			}
			res.Body.Close()
			if res.StatusCode != 200 {
				t.Fatalf("tray sign-in: %d", res.StatusCode)
			}
			res, err = client.Get("http://" + u.Host + "/boot.js")
			if err != nil {
				t.Fatal(err)
			}
			boot, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || !strings.Contains(string(boot), `"desktop":true`) ||
				strings.Contains(string(boot), `"sharingError":`) != (mode != "") {
				t.Fatal("only a failed sharing startup should warn the signed-in tab")
			}
			active, _ := strconv.Atoi(u.Port())
			if r := appPageGet(t, active, "/api/settings", saved.Key); r.StatusCode != 401 {
				t.Fatalf("sharing key worked on the private fallback port: %d", r.StatusCode)
			}
			if c, err := loadAppPage(); err != nil || c != saved {
				t.Fatal("startup changed the configured port")
			}
			s := p.state("")
			if s.Serving || s.Link != "" || s.Mode != mode {
				t.Fatal("startup advertised a different shared port")
			}
			if mode != "" {
				if s.Port != port || s.Error != errPortTaken(port).Error() {
					t.Fatalf("missing sharing error for port %d: %s", port, s.Error)
				}
				if code, _ := appPagePost(t, `{"port":`+strconv.Itoa(port)+`}`); code != 400 {
					t.Fatalf("busy retry: %d", code)
				}
				if retry, err := p.link("/?view=settings"); err != nil || retry != link {
					t.Fatal("failed Apply broke the tray")
				}
				hold.Close()
				if p.state("").Serving {
					t.Fatal("sharing retried on its own")
				}
				if code, s := appPagePost(t, `{"port":`+strconv.Itoa(port)+`}`); code != 200 || !s.Serving || s.Error != "" || s.Mode != mode || s.Port != port {
					t.Fatalf("explicit Apply: %d, scope=%q, error=%q", code, s.Mode, s.Error)
				}
				return
			}
			if s.Port != active || s.Error != "" {
				t.Fatal("private startup should show its actual port without an error")
			}
			for _, next := range []string{"local", "lan", ""} {
				code, s := appPagePost(t, `{"mode":"`+next+`"}`)
				if code != 200 || s.Mode != next || s.Port != active || s.Serving != (next != "") || (s.Serving && !strings.HasPrefix(s.Link, "http://"+u.Host+"/?k=")) {
					t.Fatalf("changing scope to %q lost the active port: status %d, port %d", next, code, s.Port)
				}
			}
		})
	}
}
