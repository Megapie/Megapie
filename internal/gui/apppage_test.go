package gui

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/gui/core"
	"github.com/yetone/magpie/internal/gui/web"
	"github.com/yetone/magpie/internal/testenv"
)

// appPageTest is a fresh home and a fresh appPage in appPageServer's place,
// its page a teapot that says it was reached. Whatever it serves is closed
// when the test ends.
func appPageTest(t *testing.T, reached *bool) *appPage {
	t.Helper()
	onePortHome(t)
	g := gateway.New()
	prevGW := served.Swap(g)
	p := &appPage{}
	p.mk = func() http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			*reached = true
			rw.WriteHeader(http.StatusTeapot)
		})
	}
	prev := appPageServer
	appPageServer = p
	t.Cleanup(func() {
		p.close()
		appPageServer = prev
		served.Store(prevGW)
	})
	return p
}

// appPagePost is POST /api/web-page on the app's windows' API.
func appPagePost(t *testing.T, body string) (int, appPageJSON) {
	t.Helper()
	mux := http.NewServeMux()
	appPageRoutes(mux, false)
	r := httptest.NewRequest("POST", "/api/web-page", strings.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var s appPageJSON
	json.Unmarshal(w.Body.Bytes(), &s)
	return w.Code, s
}

// noRedirect is a client that shows a redirect rather than following it.
var noRedirect = &http.Client{
	Timeout:       5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func appPageGet(t *testing.T, port int, path, cookie string, hdr ...string) *http.Response {
	t.Helper()
	r, _ := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(port)+path, nil)
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: "magpie_web_" + strconv.Itoa(port), Value: cookie})
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := noRedirect.Do(r)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	res.Body.Close()
	return res
}

// jiakun_zhao on X: the page the app's window shows, served to a browser
// (through a Cloudflare tunnel) by the app itself rather than `magpie web`
// kept running beside it. It is off until Settings turns it on, and never
// answers without its key: not the page, not its API, not the gateway's
// client routes without a gateway key; a new key turns every browser
// signed in with the old one away.
func TestAppPageServesOnlyWithItsKey(t *testing.T) {
	var reached bool
	p := appPageTest(t, &reached)
	if err := p.start(http.NotFoundHandler(), nil); err != nil {
		t.Fatal(err)
	}
	if s := p.state(""); s.Serving || s.Link != "" {
		t.Error("a new home advertised a shared link")
	}
	port := freePort(t)

	code, s := appPagePost(t, `{"mode":"local","port":`+strconv.Itoa(port)+`}`)
	if code != 200 || !s.Serving || s.Mode != "local" || s.Port != port {
		t.Fatalf("turned on: %d %+v", code, s)
	}
	key := strings.TrimPrefix(s.Link, "http://127.0.0.1:"+strconv.Itoa(port)+"/?k=")
	if web.CheckKey(key) != nil || key == s.Link {
		t.Fatalf("the link carries no key: %q", s.Link)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(appPageFile()); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("web-page.json: %v %v, want 0600", fi.Mode(), err)
		}
	}
	if b, _ := os.ReadFile(appPageFile()); !strings.Contains(string(b), key) {
		t.Errorf("the key is not in web-page.json: %s", b)
	}
	// only on this computer
	if _, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), time.Second); err != nil {
		t.Fatal(err)
	}
	if p.conf.addr() != "127.0.0.1:"+strconv.Itoa(port) {
		t.Errorf("local listens on %q", p.conf.addr())
	}

	for _, c := range []struct {
		name, path, cookie string
		hdr                []string
	}{
		{"the page", "/", "", nil},
		{"the page, as a browser", "/", "", []string{"Accept", "text/html"}},
		{"the API", "/api/state", "", nil},
		{"the API, from another host", "/api/state", "", []string{"Host", "rebind.attacker.example:" + strconv.Itoa(port)}},
		{"the API, Origin null", "/api/state", "", []string{"Origin", "null"}},
		{"the API, a wrong cookie", "/api/state", "0123456789abcdef-wrong", nil},
		{"the page, a wrong key in the link", "/?k=0123456789abcdef-wrong", "", nil},
	} {
		res := appPageGet(t, port, c.path, c.cookie, c.hdr...)
		if res.StatusCode == http.StatusTeapot || res.StatusCode == 200 || res.StatusCode == http.StatusSeeOther {
			t.Errorf("%s without the key: %d", c.name, res.StatusCode)
		}
	}
	if reached {
		t.Fatal("the page was reached without its key")
	}
	// a browser turned away is told where the app's key is: no magpie
	// web printed a link for it (jenryai on X)
	{
		r, _ := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(port)+"/", nil)
		r.Header.Set("Accept", "text/html")
		res, err := noRedirect.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized || !strings.Contains(string(b), "Settings › Network and sharing › Browser access") || strings.Contains(string(b), "printed when it started") || strings.Contains(string(b), key) {
			t.Errorf("turned away from the app's page: %d %s", res.StatusCode, b)
		}
	}
	// the gateway's client routes on the page's port need a gateway key,
	// from this computer too (a tunnel's requests come from loopback)
	if res := appPageGet(t, port, "/v1/models", ""); res.StatusCode == 200 {
		t.Errorf("/v1/models without a gateway key: %d", res.StatusCode)
	}
	// shared: a gateway key, and nothing less, lets an agent through
	gwKey := onePortKey(t)
	if res := appPageGet(t, port, "/v1/models", ""); res.StatusCode == 200 {
		t.Errorf("/v1/models shared, without a gateway key: %d", res.StatusCode)
	}
	if res := appPageGet(t, port, "/v1/models", key); res.StatusCode == 200 {
		t.Errorf("/v1/models with the page's cookie alone: %d", res.StatusCode)
	}
	if res := appPageGet(t, port, "/v1/models", "", "Authorization", "Bearer "+gwKey); res.StatusCode != 200 {
		t.Errorf("/v1/models with a gateway key: %d", res.StatusCode)
	}

	res := appPageGet(t, port, "/?k="+key, "")
	var cookie string
	for _, c := range res.Cookies() {
		if c.Name == "magpie_web_"+strconv.Itoa(port) {
			cookie = c.Value
		}
	}
	if res.StatusCode != http.StatusSeeOther || cookie != key {
		t.Fatalf("the link: %d, cookie %q", res.StatusCode, cookie)
	}
	if res := appPageGet(t, port, "/api/state", cookie); res.StatusCode != http.StatusTeapot {
		t.Fatalf("signed in: %d", res.StatusCode)
	}

	// a new key: the old cookie is turned away, the new link signs in
	code, s = appPagePost(t, `{"newKey":true}`)
	if code != 200 || !s.Serving || strings.Contains(s.Link, key) {
		t.Fatalf("new key: %d %+v", code, s)
	}
	reached = false
	if res := appPageGet(t, port, "/api/state", cookie); res.StatusCode != http.StatusUnauthorized || reached {
		t.Errorf("the old key's cookie after a new key: %d", res.StatusCode)
	}
	if res := appPageGet(t, port, strings.TrimPrefix(s.Link, "http://127.0.0.1:"+strconv.Itoa(port)), ""); res.StatusCode != http.StatusSeeOther {
		t.Errorf("the new link: %d", res.StatusCode)
	}

	// Disabling sharing retains the private page and revokes the shared key.
	if code, s = appPagePost(t, `{"mode":""}`); code != 200 || s.Serving || s.Link != "" || s.Port != port {
		t.Fatalf("turned off: %d %+v", code, s)
	}
	if res := appPageGet(t, port, "/api/state", key); res.StatusCode != 401 {
		t.Fatalf("old shared session on the private listener: %d", res.StatusCode)
	}
}

// The port stays private until Settings successfully applies the choice.
func TestAppPageBusyPortNeedsApply(t *testing.T) {
	var reached bool
	p := appPageTest(t, &reached)
	if err := p.start(http.NotFoundHandler(), nil); err != nil {
		t.Fatal(err)
	}
	before := p.state("")
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	port := held.Addr().(*net.TCPAddr).Port
	body := `{"mode":"local","port":` + strconv.Itoa(port) + `}`
	if code, s := appPagePost(t, body); code != 400 || s.Error != errPortTaken(port).Error() || s.Link != "" {
		t.Fatalf("busy port: HTTP %d, error %s", code, s.Error)
	}
	held.Close()
	if s := p.state(""); s.Serving || s.Port != before.Port || s.Link != "" {
		t.Fatal("failed change replaced the private port")
	}
	if _, err := os.Stat(appPageFile()); !os.IsNotExist(err) {
		t.Error("busy port saved for next startup")
	}
	if code, s := appPagePost(t, `{"newKey":true}`); code != 200 || s.Serving || s.Link != "" {
		t.Error("changing a key turned on a previously blocked listener")
	}
	if code, s := appPagePost(t, body); code != 200 || !s.Serving || s.Error != "" || s.Link == "" {
		t.Fatalf("after applying a free port: serving=%v, error=%s", s.Serving, s.Error)
	}
}

// A web-page.json that can't be read as a choice serves nothing, and says
// why; Settings writes it anew only with the whole choice.
func TestAppPageUnreadFileServesNothing(t *testing.T) {
	for _, body := range []string{
		"{not json",
		`{"mode":"local","port":3430}`,
		`{"mode":"local","port":70000,"key":"0123456789abcdef-test"}`,
		`{"mode":"everywhere","key":"0123456789abcdef-key"}`,
	} {
		var reached bool
		p := appPageTest(t, &reached)
		if err := os.MkdirAll(strings.TrimSuffix(appPageFile(), "web-page.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(appPageFile(), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := p.start(http.NotFoundHandler(), nil); err != nil {
			t.Fatal(err)
		}
		if s := p.state(""); s.Serving || s.Error == "" || s.Link != "" {
			t.Errorf("%s: %+v", body, s)
		}
		if code, _ := appPagePost(t, `{"newKey":true}`); code == 200 {
			t.Errorf("%s: a new key alone wrote the file", body)
		}
		if code, s := appPagePost(t, `{"mode":""}`); code != 200 || s.Error != "" {
			t.Errorf("%s: turned off: %d %+v", body, code, s)
		}
	}
}

func TestAppPageLeavesTheGatewayItsPort(t *testing.T) {
	for _, saved := range []int{0, freePort(t)} {
		t.Run(strconv.Itoa(saved), func(t *testing.T) {
			var reached bool
			p := appPageTest(t, &reached)
			c := appPageConf{Mode: "local", Port: saved, Key: web.NewKey()}
			t.Setenv("MAGPIE_ADDR", "127.0.0.1:"+strconv.Itoa(c.port()))
			if err := saveAppPage(c); err != nil {
				t.Fatal(err)
			}
			if err := p.start(http.NotFoundHandler(), nil); err != nil {
				t.Fatal(err)
			}
			if s := p.state(""); s.Serving || !strings.Contains(s.Error, strconv.Itoa(c.port())) || s.Link != "" {
				t.Fatalf("expected a gateway port error for sharing, got %s", s.Error)
			}
			link, err := p.link("/?view=settings")
			if err != nil || strings.HasPrefix(link, "http://"+c.local()+"/") {
				t.Fatal("tray did not leave the gateway its port")
			}
		})
	}
}

// Settings turns down what isn't a choice: a mode not known, a port below
// 1024 or the gateway's own.
func TestAppPageTurnsDownBadChoices(t *testing.T) {
	var reached bool
	appPageTest(t, &reached)
	gwPort := freePort(t)
	t.Setenv("MAGPIE_ADDR", "127.0.0.1:"+strconv.Itoa(gwPort))
	for _, body := range []string{`{"mode":"everywhere"}`, `{"port":80}`, `{"port":70000}`, `{"port":` + strconv.Itoa(gwPort) + `}`} {
		if code, _ := appPagePost(t, body); code == 200 {
			t.Errorf("%s was taken", body)
		}
	}
	if _, err := os.Stat(appPageFile()); err == nil {
		t.Error("a choice turned down was written")
	}
}

// A browser on the app's page is a browser tab: its page says web, the
// app's Browser access isn't on its API (it can't turn the page off under
// itself, nor read the key), and it doesn't make the app's own windows
// `magpie web`'s (webPage).
func TestAppPageBrowserIsATab(t *testing.T) {
	onePortHome(t)
	webPage.Store(false)
	t.Cleanup(func() { webPage.Store(false) })
	b := appWebHost{webHost{}, nil}
	if !isWeb(b) || ownWeb(b) {
		t.Fatalf("isWeb %v, ownWeb %v", isWeb(b), ownWeb(b))
	}
	h := Handler(b, nil)
	if webPage.Load() {
		t.Error("the app's page set webPage, as megapie web's does")
	}
	for _, m := range []string{"GET", "POST"} {
		r := httptest.NewRequest(m, "/api/web-page", strings.NewReader(`{"mode":"lan"}`))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code == 200 {
			t.Errorf("%s /api/web-page from the browser: %d %s", m, w.Code, w.Body)
		}
	}
	if _, err := os.Stat(appPageFile()); err == nil {
		t.Error("the browser wrote web-page.json")
	}
	r := httptest.NewRequest("GET", "/boot.js", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), `"web":true`) {
		t.Errorf("boot.js doesn't say web: %.200s", w.Body)
	}
	// the app's own windows have it
	r = httptest.NewRequest("GET", "/api/web-page", nil)
	w = httptest.NewRecorder()
	Handler(nil, nil).ServeHTTP(w, r)
	if w.Code != 200 {
		t.Errorf("GET /api/web-page from the app: %d", w.Code)
	}
}

func TestStoppingAlsoClosesBrowserAccess(t *testing.T) {
	var reached bool
	p := appPageTest(t, &reached)
	if err := p.start(http.NotFoundHandler(), nil); err != nil {
		t.Fatal(err)
	}
	previous := backend
	backend = core.New(&served)
	t.Cleanup(func() { backend = previous })
	addr := testenv.DeadAddr(t)
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	code, s := appPagePost(t, `{"mode":"local","port":`+port+`}`)
	if code != 200 || !s.Serving {
		t.Fatalf("enable browser access: %d %+v", code, s)
	}
	StopServing()
	if err := p.change(appPageChange{}); err == nil {
		t.Fatal("restarted sharing after shutdown")
	}
	if p.state("").Serving || p.srv != nil {
		t.Fatal("browser access still running after shutdown")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
}

func TestDesktopAndSharingUseOnePort(t *testing.T) {
	onePortHome(t)
	p := &appPage{}
	previous := appPageServer
	appPageServer = p
	t.Cleanup(func() { p.close(); appPageServer = previous })
	base := testenv.DeadAddr(t)
	addr, err := net.ResolveTCPAddr("tcp", base)
	if err != nil {
		t.Fatal(err)
	}
	if err := saveAppPage(appPageConf{Port: addr.Port}); err != nil {
		t.Fatal(err)
	}
	host := webHost{quit: func() { t.Error("unexpected quit") }}
	if err := p.start(Handler(desktopTab{host}, nil), host); err != nil {
		t.Fatal(err)
	}
	open := func() string {
		t.Helper()
		link, err := p.link("/?view=settings&tab=network")
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(link)
		if err != nil || u.Host != base {
			t.Fatal("tray did not use the configured web port")
		}
		return link
	}
	ask := func(c *http.Client, method, target, body string, status int) string {
		t.Helper()
		r, err := http.NewRequest(method, target, strings.NewReader(body))
		if err != nil {
			t.Fatal("invalid address")
		}
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		res, err := c.Do(r)
		if err != nil {
			if urlErr, ok := err.(*url.Error); ok {
				err = urlErr.Err
			}
			t.Fatalf("%s request failed: %v", method, err)
		}
		defer res.Body.Close()
		if res.StatusCode != status {
			t.Fatalf("%s request: got %d, want %d", method, res.StatusCode, status)
		}
		if status == 200 && r.URL.Path == "/api/web-page" && res.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s settings response can be cached with a sign-in link", method)
		}
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	client := func() *http.Client {
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Client{Jar: jar, Timeout: 5 * time.Second}
	}
	tab, guest := client(), client()
	link := open()
	origin := "http://" + base
	ask(guest, "GET", origin+"/api/settings", "", 401)
	ask(tab, "GET", link, "", 200)
	ask(client(), "GET", link, "", 200)
	checkTab := func() {
		t.Helper()
		boot := ask(tab, "GET", origin+"/boot.js", "", 200)
		if !strings.Contains(boot, `"desktop":true`) {
			t.Fatal("signed-in tab lost desktop controls")
		}
		ask(tab, "GET", origin+"/api/web-page", "", 200)
	}
	checkTab()
	configure := func(input string) appPageJSON {
		t.Helper()
		body := ask(tab, "POST", origin+"/api/web-page", input, 200)
		var s appPageJSON
		if err := json.Unmarshal([]byte(body), &s); err != nil {
			t.Fatal(err)
		}
		if s.Error != "" || s.Serving != (s.Mode != "") {
			t.Fatalf("sharing %s, serving=%v: %s", s.Mode, s.Serving, s.Error)
		}
		return s
	}
	s := configure(`{"mode":"local"}`)
	if !strings.HasPrefix(s.Link, origin+"/?k=") {
		t.Fatal("shared link on a second port")
	}
	ask(guest, "GET", origin+"/api/settings", "", 401)
	ask(guest, "GET", s.Link, "", 200)
	ask(guest, "GET", origin+"/api/settings", "", 200)
	ask(guest, "GET", origin+"/api/web-page", "", 404)
	if strings.Contains(ask(guest, "GET", origin+"/boot.js", "", 200), `"desktop":true`) {
		t.Fatal("shared key got desktop controls")
	}
	checkTab()
	configure(`{"mode":"lan"}`)
	checkTab()
	ask(guest, "GET", origin+"/api/settings", "", 200)
	configure(`{"newKey":true}`)
	ask(guest, "GET", origin+"/api/settings", "", 401)
	checkTab()
	configure(`{"mode":""}`)
	checkTab()
	ask(guest, "GET", s.Link, "", 401)
	ask(guest, "GET", origin+"/v1/models", "", 401)
	ask(guest, "GET", open(), "", 200)
	newHost := testenv.DeadAddr(t)
	_, port, err := net.SplitHostPort(newHost)
	if err != nil {
		t.Fatal(err)
	}
	reply := ask(tab, "POST", origin+"/api/web-page", `{"mode":"local","port":`+port+`}`, 200)
	var moved struct {
		Next string `json:"next"`
	}
	if err := json.Unmarshal([]byte(reply), &moved); err != nil {
		t.Fatal(err)
	}
	next, err := url.Parse(moved.Next)
	if err != nil || next.Host != newHost || next.Path != "/" || next.Query().Get("tab") != "network" {
		t.Fatal("port change lost the settings page")
	}
	origin = "http://" + newHost
	ask(tab, "GET", moved.Next, "", 200)
	ask(client(), "GET", moved.Next, "", 401)
	checkTab()
}
