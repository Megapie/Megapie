// Package web serves browser pages without a native window system.
package web

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/gzhttp"
	"github.com/klauspost/compress/gzip"

	"github.com/yetone/magpie/internal/duplex"
	"github.com/yetone/magpie/internal/gateway"
)

const DefaultPort = 3430

// Listen applies the gateway's TLS settings. Loopback also accepts HTTP
// so a tray link needs no certificate for 127.0.0.1.
func Listen(addr string) (net.Listener, error) {
	// On macOS a wildcard bind can succeed beside a loopback listener
	// (SO_REUSEADDR). The local sign-in link would go to that process.
	host, port, err := net.SplitHostPort(addr)
	if err == nil && port != "0" && (host == "" || net.ParseIP(host).IsUnspecified()) {
		local, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", port))
		if err != nil {
			return nil, err
		}
		if err = local.Close(); err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	secured, err := gateway.ServeTLS(ln)
	if err != nil {
		ln.Close()
		return nil, err
	}
	return secured, nil
}

// Server waits for Serve to release its listener even if Close runs
// before net/http registers that listener (net/http.Server.Serve).
type Server struct {
	http    http.Server
	serving sync.WaitGroup
}

func Serve(ln net.Listener, page http.Handler) *Server {
	s := &Server{http: http.Server{Addr: ln.Addr().String(), Handler: page, ReadHeaderTimeout: 30 * time.Second}}
	s.serving.Go(func() {
		if err := s.http.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("browser: %v", err)
		}
	})
	return s
}

// The settings request changing scope can be on this very listener.
// Wait for the socket, letting that request finish its response.
func (s *Server) Retire() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.http.Shutdown(ctx); err != nil {
			log.Printf("browser: %v", err)
			s.Close()
		}
	}()
	s.serving.Wait()
}

func (s *Server) Close() { s.Drain(nil) }

// Drain waits for requests that arrived on the page port while the
// gateway drains, including the agents using that port.
func (s *Server) Drain(gw *gateway.Server) {
	defer s.serving.Wait()
	if gw != nil && gw.Draining() {
		ctx, cancel := context.WithTimeout(context.Background(), gw.Grace())
		defer cancel()
		if s.http.Shutdown(ctx) == nil {
			return
		}
	}
	if err := s.http.Close(); err != nil {
		log.Printf("browser: %v", err)
	}
}

// SameOrigin turns away a request for /api that another page sent with
// the page's cookie. The cookie is SameSite=Lax, so a browser sends it
// with any request one site sends another, and a site is the registrable
// domain without the port: a page on another port of 127.0.0.1 or of the
// LAN address, or on a sibling name behind the same reverse proxy, could
// POST a stdio MCP server to /api/library/servers/save as text/plain in
// no-cors mode and start it with /api/library/mcp/check, which is code run
// as the user. Only the page itself may write: a write (any method but
// GET, HEAD and OPTIONS) is judged by net/http's CrossOriginProtection,
// which takes the browser's Sec-Fetch-Site (same-origin, or none for what
// the user did) and, from a browser too old to send it, an Origin that is
// absent or names the request's own Host or MAGPIE_PUBLIC_URL. A read is
// turned away too when the browser says another origin sent it, so that
// no GET route that does something (an import read once, a sign-in
// started) is any page's to call, whether or not it answers.
func SameOrigin(next http.Handler) http.Handler {
	own := CheckOrigin()
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(rw, r)
			return
		}
		if err := own(r); err != nil {
			log.Printf("megapie web: turned away %s %s from another page (Origin %q): %v", r.Method, r.URL.Path, r.Header.Get("Origin"), err)
			http.Error(rw, "MegaPie's API answers MegaPie's own page only", http.StatusForbidden)
			return
		}
		next.ServeHTTP(rw, r)
	})
}

// CheckOrigin is SameOrigin's judge: nil for a request the page itself
// sent, else why not.
func CheckOrigin() func(*http.Request) error {
	cop := http.NewCrossOriginProtection()
	if u, err := url.Parse(gateway.PublicURL()); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
		// behind a proxy that passes on a Host of its own, the page's
		// address is the one the user named
		if err := cop.AddTrustedOrigin(u.Scheme + "://" + u.Host); err != nil {
			log.Printf("megapie web: MAGPIE_PUBLIC_URL %s is no origin: %v", u, err)
		}
	}
	return func(r *http.Request) error {
		if err := cop.Check(r); err != nil {
			return err
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			return errors.New("Sec-Fetch-Site " + site)
		}
		return nil
	}
}

// Compress gzips what `magpie web` sends a browser that takes it: the
// page's scripts, styles and SVG icons, and the API's JSON. They went out
// as they are, about 4 MB for a first load before any data, and the
// routing trace's JSON grows with every account a request could go to; a
// browser over a 3 Mbps link to a server waited for all of it (akic404 on
// Discord). They shrink to about a quarter, the JSON to a twentieth.
// Pictures already compressed go as they are.
//
// The app's own window gets the page from inside the process, with no
// network between, so only `magpie web` compresses.
//
// A gzipped file's ETag says so ("…-gzip"), as a validator of other bytes;
// asked for again with it, the file is still a 304. A few bytes of padding
// keyed to the content keep a response's compressed size from telling
// exactly what it holds (BREACH): the page carries keys.
//
// The API's answers are compressed statelessly (webAPILevel). A page
// polls them every few seconds, and a pooled writer at the usual level
// holds about 1 MB that every garbage collection lets go of; with one
// every few seconds, most answers built that megabyte again (5x the
// time of compressing with one kept). A stateless writer builds ~1 KB,
// and JSON comes out at about a sixth of its size instead of an eighth.
// The scripts, asked for once and then answered 304, keep the usual
// level: app.js is a fifth smaller with it.
func Compress(next http.Handler) http.Handler {
	wrap, err := webGzip(gzip.DefaultCompression)
	if err != nil {
		return next
	}
	api, err := webGzip(webAPILevel)
	if err != nil {
		return next
	}
	gz, gzAPI := wrap(next), api(next)
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if tag := r.Header.Get("If-None-Match"); strings.Contains(tag, gzipETag+`"`) {
			r.Header.Set("If-None-Match", strings.ReplaceAll(tag, gzipETag+`"`, `"`))
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			gzAPI.ServeHTTP(rw, r)
			return
		}
		gz.ServeHTTP(rw, r)
	})
}

// webAPILevel is how the API's answers are compressed (Compress).
const webAPILevel = gzip.StatelessCompression

func webGzip(level int) (func(http.Handler) http.HandlerFunc, error) {
	return gzhttp.NewWrapper(
		gzhttp.CompressionLevel(level),
		gzhttp.ContentTypeFilter(compressible),
		gzhttp.SuffixETag(gzipETag),
		gzhttp.RandomJitter(32, 0, false),
	)
}

// gzipETag ends the ETag of a gzipped response.
const gzipETag = "-gzip"

// compressible: text, scripts, JSON and SVG; not PNG, WebP, ICO or JPEG,
// and not an event stream, which gzip holds back until a block fills (a
// plugin page's service streams a chat's tokens, servePageService).
func compressible(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	if ct == "text/event-stream" {
		return false
	}
	return strings.HasPrefix(ct, "text/") || strings.HasSuffix(ct, "javascript") ||
		strings.HasSuffix(ct, "json") || ct == "image/svg+xml"
}

// Shared exposes the gateway's client routes alongside a signed-in page.
// The desktop installs these routes only while sharing is enabled.
func Shared(current func() *gateway.Server, page http.Handler) http.Handler {
	return closesWhenDraining(current, onePort(current, gateway.AllowGuard(page)))
}

// closesWhenDraining has each reply the page port gives while this
// process's gateway drains (a SIGTERM) close its connection, as the
// gateway's own do: an agent that sends /v1 here and kept its connection
// alive then dials the Service's next pod for its next request, rather
// than sending it on a connection the drain's end closes.
func closesWhenDraining(current func() *gateway.Server, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gw := current(); gw != nil && gw.Draining() {
			w.Header().Set("Connection", "close")
		}
		h.ServeHTTP(w, r)
	})
}

// onePort hands the gateway's client routes (gateway.ClientPath: /v1/…,
// /v1beta/…, /mcp/…) on the page's port to the gateway, so the page and the
// agents share one address and a reverse proxy needs one location for both
// (zgcwkj on Discord). Each such request is judged by the gateway's own
// guards (Server.Front), not the page's key, and always as one from
// another machine (gateway.FromPagePort): it needs a gateway key and
// magpie shared, from loopback too. This port is the one put behind a
// proxy or a forward, and a raw TCP forward or a proxy that adds no
// forwarding header arrives from loopback looking like an agent here
// (reported privately by Coffemon). Agents here use the gateway's own
// port. Everything else (the page, its /api/*) stays behind the page's
// allow list and key.
func onePort(current func() *gateway.Server, page http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if !gateway.ClientPath(r.URL.Path) {
			page.ServeHTTP(rw, r)
			return
		}
		r = gateway.FromPagePort(r)
		if gw := current(); gw != nil {
			gw.Front().ServeHTTP(rw, r)
			return
		}
		duplex.Serve(toGateway, rw, r)
	})
}

// toGateway passes a client route on to the gateway another magpie serves
// here (the service, the app), as it came: its Host, so a rebound page's
// name is still refused, and its forwarding headers, so a request a proxy
// passed on is still one from another machine. It carries the page
// port's mark (gateway.PagePortHeader, set by onePort), so the gateway
// judges it as from another machine wherever it came from; and it always
// carries an X-Forwarded-For (the peer's address added), so a gateway of
// an older magpie, which doesn't know the mark, still does.
var toGateway = &httputil.ReverseProxy{
	Rewrite: func(pr *httputil.ProxyRequest) {
		u, _ := url.Parse(gateway.URL())
		pr.SetURL(u)
		pr.Out.Host = pr.In.Host
		// Rewrite starts from a request with these taken off
		for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
			if v := pr.In.Header.Values(h); len(v) > 0 {
				pr.Out.Header[h] = append([]string(nil), v...)
			}
		}
		if !LoopbackPeer(pr.In.RemoteAddr) {
			pr.SetXForwarded()
		} else if pr.Out.Header.Get("X-Forwarded-For") == "" {
			h, _, _ := net.SplitHostPort(pr.In.RemoteAddr)
			pr.Out.Header.Set("X-Forwarded-For", h)
		}
	},
	FlushInterval: -1, // streams as they come
	ErrorHandler: func(rw http.ResponseWriter, r *http.Request, err error) {
		log.Printf("megapie web: %s %s: the gateway at %s: %v", r.Method, r.URL.Path, gateway.URL(), err)
		http.Error(rw, "MegaPie's gateway at "+gateway.URL()+" doesn't answer: "+err.Error(), http.StatusBadGateway)
	},
}

// LoopbackPeer: addr (a RemoteAddr) is on this computer's loopback.
func LoopbackPeer(addr string) bool {
	h, _, err := net.SplitHostPort(addr)
	ip := net.ParseIP(h)
	return err == nil && ip != nil && ip.IsLoopback()
}
