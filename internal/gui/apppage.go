package gui

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/gui/web"
	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/settings"
)

// The tray and shared links use one listener. Only shared links use the
// key in web-page.json, kept outside synced settings on this computer.
// Local sharing accepts a tunnel on loopback. LAN sharing binds all
// interfaces. Both use the same guards and client routes as megapie web.

// appPageFile is where the app's page's choice and key are kept, 0600.
func appPageFile() string { return filepath.Join(settings.Dir(), "web-page.json") }

// appPageConf is web-page.json: Mode "" (off), "local" or "lan"; Port 0
// for web.DefaultPort; Key the link's.
type appPageConf struct {
	Mode string `json:"mode,omitempty"`
	Port int    `json:"port,omitempty"`
	Key  string `json:"key,omitempty"`
}

func (c appPageConf) port() int {
	if c.Port == 0 {
		return web.DefaultPort
	}
	return c.Port
}

func (c appPageConf) local() string { return "127.0.0.1:" + strconv.Itoa(c.port()) }

func (c appPageConf) addr() string {
	if c.Mode == "lan" {
		return "0.0.0.0:" + strconv.Itoa(c.port())
	}
	return c.local()
}

// loadAppPage reads web-page.json. A file that can't be read or parsed is
// off, and says why: nothing is served on a choice not known.
func loadAppPage() (appPageConf, error) {
	var c appPageConf
	b, err := os.ReadFile(appPageFile())
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return appPageConf{}, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return appPageConf{}, fmt.Errorf("%s: %w", appPageFile(), err)
	}
	if c.Mode != "" && c.Mode != "local" && c.Mode != "lan" {
		return appPageConf{}, fmt.Errorf("%s: mode is local, lan or off, not %q", appPageFile(), c.Mode)
	}
	if c.Port != 0 {
		if err := appPagePortNumber(c.Port); err != nil {
			return appPageConf{}, fmt.Errorf("%s: %w", appPageFile(), err)
		}
	}
	if c.Mode != "" && web.CheckKey(c.Key) != nil {
		return appPageConf{}, errors.New("the page has no key yet")
	}
	return c, nil
}

// saveAppPage writes web-page.json readable by its owner alone: it holds
// the key that opens every setting and key magpie has.
func saveAppPage(c appPageConf) error {
	p := appPageFile()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	// made 0600 before anything is in it, so WriteAtomic keeps that mode
	if f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
		f.Close()
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := edit.WriteAtomic(p, append(b, '\n')); err != nil {
		return err
	}
	return os.Chmod(p, 0o600)
}

// appWebHost presents the shared UI and delegates lifecycle actions to
// the app that owns the tray.
type appWebHost struct {
	webHost
	app Windows
}

// conf describes the live listener. A failed sharing choice stays on disk
// and in Settings while the tray runs on a free loopback port.
type appPage struct {
	mu      sync.Mutex
	srv     *web.Server
	conf    appPageConf
	closed  bool
	problem *appPageJSON

	trayKey     string
	tab, shared http.Handler
	mk          func() http.Handler
}

var appPageServer = &appPage{}

const (
	appPageWhere = "the k= in the link in the MegaPie app's Settings › Network and sharing › Browser access"
	trayCookie   = "magpie_tray"
)

func (p *appPage) start(tab http.Handler, app Windows) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.trayKey = web.NewKey()
	p.tab = webGuard(trayCookie, p.trayKey, "in the link opened from the MegaPie tray", web.SameOrigin(tab))
	if app != nil {
		p.mk = sync.OnceValue(func() http.Handler {
			return Handler(appWebHost{webHost{quit: app.Quit}, app}, nil)
		})
	}
	var c appPageConf
	if p.mk != nil {
		var err error
		c, err = loadAppPage()
		if err != nil {
			p.problem = &appPageJSON{Port: c.port(), Error: err.Error()}
		}
	}
	return p.serve(c, true)
}

func (p *appPage) close() {
	p.mu.Lock()
	p.closed = true
	srv := p.srv
	p.srv, p.shared = nil, nil
	p.mu.Unlock()
	if srv != nil {
		srv.Drain(ServedGateway())
	}
}

func (p *appPage) link(path string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.srv == nil {
		return "", http.ErrServerClosed
	}
	return "http://" + p.conf.local() + path + "&k=" + p.trayKey, nil
}

func (p *appPage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	shared, host := p.shared, p.conf.local()
	p.mu.Unlock()
	if shared != nil {
		key := r.URL.Query().Get("k")
		if c, err := r.Cookie(trayCookie); key == "" && err == nil {
			key = c.Value
		}
		if key != p.trayKey || gateway.ClientPath(r.URL.Path) {
			shared.ServeHTTP(w, r)
			return
		}
	}
	origin := r.Header.Get("Origin")
	if r.Host != host || !web.LoopbackPeer(r.RemoteAddr) || gateway.HasForwardingHeaders(r) ||
		(origin != "" && origin != "http://"+host && !strings.HasPrefix(r.URL.Path, PluginPagePrefix)) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	p.tab.ServeHTTP(w, r)
}

func (p *appPage) serve(c appPageConf, startup bool) error {
	if p.closed || p.tab == nil || (c.Mode != "" && p.mk == nil) {
		return http.ErrServerClosed
	}
	if p.srv == nil || p.conf.addr() != c.addr() {
		if p.srv != nil && p.conf.port() == c.port() {
			p.srv.Retire()
			p.srv = nil
		}
		var ln net.Listener
		err := appPagePortOK(c.port())
		if err == nil {
			ln, err = web.Listen(c.addr())
			if err != nil {
				if !errors.Is(err, syscall.EADDRINUSE) && !errors.Is(err, syscall.Errno(10048)) && !proc.PortReserved(err) {
					return err
				}
				err = errPortBlocked(c.port(), err)
			}
		}
		if err != nil {
			if !startup {
				return err
			}
			if c.Mode != "" {
				p.problem = &appPageJSON{Mode: c.Mode, Port: c.port(), Error: err.Error()}
				c.Mode = ""
			}
			ln, err = web.Listen("127.0.0.1:0")
			if err != nil {
				return err
			}
		}
		if p.srv != nil {
			p.srv.Retire()
		}
		c.Port = ln.Addr().(*net.TCPAddr).Port
		p.srv = web.Serve(ln, p)
	}
	p.conf, p.shared = c, nil
	if c.Mode != "" {
		p.shared = webServed(strconv.Itoa(c.port()), c.Key, appPageWhere, p.mk())
	}
	return nil
}

// appPageJSON is GET /api/web-page: the choice, and what came of it.
type appPageJSON struct {
	Mode    string   `json:"mode"`
	Port    int      `json:"port"`
	Serving bool     `json:"serving"`
	Link    string   `json:"link,omitempty"`    // this computer's, with the key
	Network []string `json:"network,omitempty"` // other computers', with the key ("lan")
	Error   string   `json:"error,omitempty"`
	Next    string   `json:"next,omitempty"`
	// TLS: other computers get it over HTTPS (--tls-cert)
	TLS bool `json:"tls,omitempty"`
}

func (p *appPage) state(from string) appPageJSON {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.problem != nil {
		return *p.problem
	}
	c := p.conf
	s := appPageJSON{Mode: c.Mode, Port: c.port(), Serving: p.shared != nil, TLS: gateway.TLSOn()}
	if from != "" && from != c.local() {
		s.Next = "http://" + c.local() + "/?view=settings&tab=network"
	}
	if s.Serving {
		k := "/?k=" + url.QueryEscape(c.Key)
		s.Link = "http://" + c.local() + k
		if c.Mode == "lan" {
			s.Network = web.NetworkLinks(strconv.Itoa(c.port()), k)
		}
	}
	return s
}

type appPageChange struct {
	Mode   *string `json:"mode"`
	Port   *int    `json:"port"`
	NewKey bool    `json:"newKey"`
}

func (p *appPage) change(in appPageChange) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	old := p.conf
	c := old
	if p.problem != nil && (in.Mode == nil || *in.Mode != "") {
		if in.Mode == nil && (in.Port == nil || p.problem.Mode == "") {
			return errors.New(p.problem.Error)
		}
		c.Mode, c.Port = p.problem.Mode, p.problem.Port
	}
	if in.Mode != nil {
		switch *in.Mode {
		case "", "local", "lan":
			c.Mode = *in.Mode
		default:
			return fmt.Errorf("browser access is off, local or lan, not %q", *in.Mode)
		}
	}
	if in.Port != nil {
		if err := appPagePortOK(*in.Port); err != nil {
			return err
		}
		c.Port = *in.Port
	}
	if in.NewKey || web.CheckKey(c.Key) != nil {
		c.Key = web.NewKey()
	}
	// Keep the previous listener and settings if the new port is busy.
	err := p.serve(c, false)
	if err == nil {
		err = saveAppPage(c)
	}
	if err != nil {
		return errors.Join(err, p.serve(old, false))
	}
	p.problem = nil
	if old.Key != c.Key && old.Key != "" {
		if err := dropPasskeysUnder(old.Key); err != nil {
			log.Printf("browser access: the old key's passkeys can't be removed: %v", err)
		}
	}
	return nil
}

// The tray cookie works across ports on 127.0.0.1.
func appPageRoutes(mux *http.ServeMux, desktop bool) {
	send := func(w http.ResponseWriter, from string) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, appPageServer.state(from))
	}
	mux.HandleFunc("GET /api/web-page", func(w http.ResponseWriter, r *http.Request) {
		send(w, "")
	})
	mux.HandleFunc("POST /api/web-page", func(w http.ResponseWriter, r *http.Request) {
		var in appPageChange
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
			fail(w, err)
			return
		}
		if err := appPageServer.change(in); err != nil {
			fail(w, err)
			return
		}
		from := ""
		if desktop {
			from = r.Host
		}
		send(w, from)
	})
}

// appPagePortOK says what is wrong with port for the page: it is a port of
// its own, 1024 up, not the gateway's.
func appPagePortOK(port int) error {
	if gateway.Port() == strconv.Itoa(port) {
		return fmt.Errorf("port %d is the gateway's: pick another one", port)
	}
	return appPagePortNumber(port)
}

func appPagePortNumber(port int) error {
	if port < 1024 || port > 65535 {
		return errors.New("a port is a number from 1024 to 65535")
	}
	return nil
}
