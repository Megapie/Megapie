// Package netproxy decides which proxy magpie's own requests to vendors go
// through. An app started from the Dock or the Start menu has no
// HTTPS_PROXY in its environment, so without this every call to a vendor
// that is only reachable through a proxy hangs until the agent gives up.
//
// Direct disables the proxy. Follow system uses the process environment and
// OS settings. Loopback and LAN destinations are reached directly.
package netproxy

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/netguard"
	"github.com/yetone/magpie/internal/probelog"
	"github.com/yetone/magpie/internal/settings"
)

// Install routes the default client through the global proxy settings. Its
// HTTP/2 connections are checked by Go's own pings (HTTP2Health), and
// the requests magpie sends on its own are written down (probelog).
func Install() {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.Proxy = Func
		if t.HTTP2 == nil {
			t.HTTP2 = HTTP2Health()
		}
		// a request magpie sends a provider on its own (a Test, a model
		// list) is written into the request log as it goes (probelog)
		http.DefaultClient.Transport = probelog.Transport(Dispatch(t))
	}
}

// PingAfter and PingWait: an HTTP/2 connection that has had no frame for
// PingAfter is pinged, and dropped when no answer comes within PingWait.
// The health check is the only probe of a connection whose path has died
// silently, so a turn in flight on it waits for the next one: PingAfter is
// how long a vendor's silence before a turn's first byte can cost (#4936,
// a first try read EOF 20.5s in on a connection whose tunnel a NAT or a
// relay had dropped). The budget PingAfter+PingWait is also the margin a
// body under uploadBytes needs on a slow uplink, a ping queued behind it
// answered only after the last byte (#3909): 20s covers 64KB at about
// 3KB/s.
var PingAfter, PingWait = 10 * time.Second, 10 * time.Second

// HTTP2Health is the HTTP/2 setting of a transport to the vendors. Every
// request to one host shares one HTTP/2 connection, and one gone silent
// without closing (a proxy's way out died, a NAT forgot the flow) was
// given every new request, each waiting for its transport's
// ResponseHeaderTimeout while the kernel took the writes, until a restart
// (#2843). A ping finds it, and the requests on it fail, so a group moves
// on and the next request dials anew. A live vendor answers a ping
// whatever its streams are doing, so a long wait for a first byte is
// never cut by it. But a ping's answer restarts the clock, so a wait of
// minutes is pinged every PingAfter, which Google's front end ends the
// connection for: the gateway's transports ping by CalmHTTP2 instead, and
// this is for http.DefaultTransport's short requests.
func HTTP2Health() *http.HTTP2Config {
	return &http.HTTP2Config{SendPingTimeout: PingAfter, PingTimeout: PingWait}
}

// Func is the proxy for a transport, excluding loopback and LAN destinations.
func Func(req *http.Request) (*url.URL, error) {
	p, _, err := ForRequest(req)
	return p, err
}

// ForRequest picks the same proxy as Func and says whether it came from
// an explicit environment variable.
func ForRequest(req *http.Request) (p *url.URL, configured bool, err error) {
	if err := Held(req.Context()); err != nil {
		return nil, false, err
	}
	if loopback(req.URL.Hostname()) {
		return nil, false, nil
	}
	p, configured, err = proxyForURL(req.URL)
	if p != nil && onLAN(req.URL.Hostname()) {
		return nil, false, nil
	}
	return p, configured, err
}

type holdKey struct{}

// Hold is ctx for work magpie was not asked to do and must not send: no
// request made with it through Func, or a transport Dispatch made, leaves
// the machine; each fails with err before it dials (#1518, allowance
// reads while the user has them read only when asked).
func Hold(ctx context.Context, err error) context.Context {
	return context.WithValue(ctx, holdKey{}, err)
}

// Held is the error ctx holds its requests with (Hold), nil when it holds
// none.
func Held(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	err, _ := ctx.Value(holdKey{}).(error)
	return err
}

// WithoutProvider drops host-specific TLS, HTTP and DNS settings at a provider boundary.
func WithoutProvider(ctx context.Context) context.Context {
	if clientCertOf(ctx) != nil {
		ctx = context.WithValue(ctx, clientCertKey{}, (*clientCert)(nil))
	}
	if uncheckedOf(ctx) != nil {
		ctx = context.WithValue(ctx, uncheckedKey{}, map[string]bool(nil))
	}
	if http1Of(ctx) != nil {
		ctx = context.WithValue(ctx, http1Key{}, map[string]bool(nil))
	}
	if resolveOf(ctx) != nil {
		ctx = context.WithValue(ctx, resolveKey{}, map[string][]string(nil))
	}
	return ctx
}

// HTTP1 says a request to u goes over HTTP/1.1 only, whatever its
// transport offers. internal/provider sets it to the ChatGPT backend's
// host, which Codex itself speaks HTTP/1.1 to; nil leaves every request to
// its transport.
var HTTP1 func(u *url.URL) bool

// Elsewhere sends a request that Go's own TLS can't carry another way,
// before a transport of Dispatch's dials it: ok false leaves the request
// to the transport. internal/provider sets it for OpenCode Zen's free
// tier, which answers a client that isn't Bun's 429 (zen_bun.go); nil
// leaves every request to its transport.
var Elsewhere func(req *http.Request) (res *http.Response, ok bool, err error)

// Dispatch isolates transports by TLS and HTTP settings. A proxy change drops
// the idle connections the old one dialled, which a transport, pooling
// by target host alone, would have carried over the switch (#4523). A
// request HTTP1 names, one to a host its provider asked HTTP/1.1 of
// (WithHTTP1), every request under OverHTTP1 (a download trying again
// after its HTTP/2 transfer broke off), and one to a host whose HTTP/2
// connection carried a TLS record that didn't decrypt (recordError, for h2Broken after) go
// through a clone kept for HTTP/1.1 (http1Only), and one to a host whose certificate the provider's user
// said not to check (WithUncheckedTLS) through a clone kept for that
// host alone (uncheckTLS), and one made with a provider's own TLS
// identity (WithClientCert) through a clone kept for it (clientTLS). A host whose IPv6 is taken but goes nowhere
// is dialed over IPv4 (v4Fallback), and one on the user's own network
// is given lanDial to connect (lanDialCap). Large bodies going up at once
// to one host go on connections of their own (lane).
func Dispatch(base *http.Transport) http.RoundTripper {
	held(base)
	lanDialCap(base)
	v4Fallback(base)
	return &dispatch{base: base, own: map[route]*http.Transport{}, moved: Watch()}
}

type dispatch struct {
	base *http.Transport
	mu   sync.Mutex
	own  map[route]*http.Transport
	// up is the large bodies going up on each of a host's lanes (lane)
	up map[laneKey][]int
	// moved is whether the global proxy moved since the dispatch's last
	// request: a move drops the idle connections, which would carry the
	// requests after a switch through the old proxy (#4523).
	moved func() bool
}

// route is what a request needs of its transport other than base: a
// HTTP/1.1 only, the host:port whose certificate is
// not checked, a connection no other upload is on, or any of them together.
type route struct {
	h1        bool
	whole     bool // wholeRecords
	unchecked string
	client    string // clientRoute
	resolve   string // resolveRoute
	lane      int    // which of the host's connections for uploads (lane)
}

func (d *dispatch) RoundTrip(req *http.Request) (*http.Response, error) {
	if f := Elsewhere; f != nil {
		if res, ok, err := f(req); ok {
			return res, err
		}
	}
	if res, ok, err := failingOver(req, d.send); ok {
		return res, err
	}
	return d.send(req)
}

// send is RoundTrip at one address.
func (d *dispatch) send(req *http.Request) (*http.Response, error) {
	if d.moved() {
		d.CloseIdleConnections()
	}
	broken := h2BrokenFor(req)
	r := route{h1: HTTP1 != nil && HTTP1(req.URL) || http1Asked(req) || overHTTP1(req.Context()) || broken, whole: broken, unchecked: uncheckedHost(req), client: clientRoute(req), resolve: resolveRoute(req)}
	t := d.base
	if r != (route{}) {
		t = d.transport(r)
	}
	if FreshAsked(req.Context()) {
		one := d.oneShot(t, r)
		res, err := d.sendOn(one, r, req)
		return dropAfter(one, res, err)
	}
	r, sent := d.lane(r, req)
	if r.lane > 0 {
		t = d.transport(r)
	}
	if sent != nil {
		defer sent()
		req = tellSent(req, sent)
	}
	return d.sendOn(t, r, req)
}

// sendOn is send through t, the transport for r.
func (d *dispatch) sendOn(t *http.Transport, r route, req *http.Request) (*http.Response, error) {
	if r.resolve != "" {
		// a rule is for a connection made direct: through a proxy, the
		// proxy connects to the name itself
		if u, err := proxyOf(t, req); err == nil && u == nil {
			req = req.WithContext(context.WithValue(req.Context(), directKey{}, true))
		}
	}
	res, err := v4Retry(t, req)
	if err != nil {
		if recordError(err) {
			// over HTTP/1.1 too: the tries after it go in whole records
			markH2Broken(req)
		}
		return res, err
	}
	if r.h1 {
		return res, err
	}
	if res.ProtoMajor == 2 && res.Body != nil && res.Body != http.NoBody {
		res.Body = h2Watch{ReadCloser: res.Body, req: req}
	}
	return res, err
}

// Watch detects proxy changes so a transport can retire pooled HTTP/2
// connections to the old exit (#4523).
func Watch() func() bool {
	var mu sync.Mutex
	var last Proxy
	var seen bool
	return func() bool {
		now := Proxy{URL: settings.Ref().Proxy}
		if now.URL == "" {
			if all := envOf("ALL_PROXY", "all_proxy"); all != "" {
				now.URL = all
			} else {
				now = System()
			}
		}
		mu.Lock()
		defer mu.Unlock()
		moved := seen && (last.URL != now.URL || !slices.Equal(last.Bypass, now.Bypass))
		last, seen = now, true
		return moved
	}
}

func (d *dispatch) transport(r route) *http.Transport {
	d.mu.Lock()
	defer d.mu.Unlock()
	if t, ok := d.own[r]; ok {
		return t
	}
	if len(d.own) >= 4*laneMost { // choices come and go as they are edited
		for k, t := range d.own {
			t.CloseIdleConnections()
			calmed.Delete(t)
			delete(d.own, k)
		}
	}
	t := d.base.Clone()
	if r.h1 {
		http1Only(t)
	}
	if r.whole {
		wholeRecords(t)
	}
	if r.unchecked != "" {
		uncheckTLS(t)
	}
	if r.client != "" {
		clientTLS(t, r.client)
	}
	if r.resolve != "" {
		resolveTLS(t, r.resolve)
	}
	if pool, ok := calmed.Load(d.base); ok {
		// a clone shares base's HTTP/2 connections, dialled through
		// base's proxy, until it is given its own
		t.TLSNextProto = nil
		if !r.h1 {
			CalmHTTP2WithPingInterval(t, pool.(*calmPool).pingInterval)
		}
	}
	d.own[r] = t
	return t
}

// http1Only has t, a clone, speak HTTP/1.1 only, and its TLS hello offer
// no protocol (ALPN), as Codex's does. A transport that has spoken HTTP/2
// carries h2 in its TLS config, which a clone copies, and a server that
// took it would be sent HTTP/1.1 on an HTTP/2 connection.
func http1Only(t *http.Transport) {
	var h1 http.Protocols
	h1.SetHTTP1(true)
	t.Protocols, t.ForceAttemptHTTP2 = &h1, false
	if t.TLSClientConfig != nil {
		t.TLSClientConfig.NextProtos = nil
	}
}

// wholeRecords has t, a clone, write a request in TLS records as large as
// TLS allows, as OpenSSL does (curl, Python): Go starts each connection
// on records of about one TCP segment and grows them a segment a record
// for its first 128KB (DynamicRecordSizingDisabled), and net/http hands
// TLS a request's head and first bytes 4KB at a time (WriteBufferSize),
// so a 70KB body went out as a dozen or more small records, each its own
// write. Behind a fake-IP proxy whose path mangled
// Go's requests ("tls: bad record MAC", over HTTP/1.1 too) while curl and
// Python's were answered every time (#7567, k0ngk0ng), the requests to a
// host after a record error (h2Broken) go out in the shape that got
// through: a 64KB buffer, written as 16KB records. Nothing else of the
// connection changes: its hello, its ciphers, its protocol.
func wholeRecords(t *http.Transport) {
	if t.TLSClientConfig == nil {
		t.TLSClientConfig = &tls.Config{}
	}
	t.TLSClientConfig.DynamicRecordSizingDisabled = true
	t.WriteBufferSize = 64 << 10
}

// CloseIdleConnections closes base's and every proxy's own.
func (d *dispatch) CloseIdleConnections() {
	d.base.CloseIdleConnections()
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, t := range d.own {
		t.CloseIdleConnections()
	}
}

// For is the proxy a request to u goes through; nil means direct.
func For(u *url.URL) (*url.URL, error) {
	p, _, err := proxyForURL(u)
	return p, err
}

func proxyForURL(u *url.URL) (*url.URL, bool, error) {
	if settings.Ref().Proxy == "direct" {
		return nil, false, nil
	}
	if p, err := fromEnv(u); p != nil || err != nil {
		return p, p != nil, err
	}
	sys := System()
	if sys.URL == "" || bypassed(u.Hostname(), sys.Bypass) {
		return nil, false, nil
	}
	p, err := Parse(sys.URL)
	return p, false, err
}

// Env applies the global network setting to a child process.
func Env(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	if settings.Ref().Proxy == "direct" {
		return withProxy(env, "", nil)
	}
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		if proxyVar(k) && !strings.EqualFold(k, "NO_PROXY") && strings.TrimSpace(v) != "" {
			return env
		}
	}
	sys := System()
	if sys.URL == "" {
		return env
	}
	return withProxy(env, sys.URL, sys.Bypass)
}

func proxyVar(k string) bool {
	switch strings.ToUpper(k) {
	case "HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY":
		return true
	}
	return false
}

// withProxy is env with its *_PROXY replaced by p ("" for none), and
// NO_PROXY naming loopback and bypass.
func withProxy(env []string, p string, bypass []string) []string {
	out := make([]string, 0, len(env)+8)
	for _, e := range env {
		if k, _, _ := strings.Cut(e, "="); !proxyVar(k) {
			out = append(out, e)
		}
	}
	if p == "" {
		return out
	}
	no := []string{"localhost", "127.0.0.1", "::1"}
	for _, b := range bypass {
		switch b = strings.TrimPrefix(strings.TrimSpace(b), "*"); b {
		case "", "<local>":
		default:
			no = append(no, b)
		}
	}
	nos := strings.Join(no, ",")
	return append(out, "HTTPS_PROXY="+p, "https_proxy="+p, "HTTP_PROXY="+p, "http_proxy="+p,
		"ALL_PROXY="+p, "all_proxy="+p, "NO_PROXY="+nos, "no_proxy="+nos)
}

// Parse reads a proxy address. A bare host:port means HTTP.
func Parse(s string) (*url.URL, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	return url.Parse(s)
}

// Describe says, for the settings page, what a request to u would use.
func Describe() (proxy, source string) {
	defer func() { proxy = Redact(proxy) }()
	if settings.Ref().Proxy == "direct" {
		return "", "off"
	}
	u, _ := url.Parse("https://chatgpt.com")
	if p, _ := fromEnv(u); p != nil {
		return p.String(), "environment"
	}
	sys := System()
	if sys.URL != "" {
		return sys.URL, "system"
	}
	return "", "none"
}

// Redact is a proxy address as magpie may show it: in a log line, an
// error, a status or the GUI (#852, #1886). Its user and password are
// left out, and the rest kept as it was written (no scheme added to one
// written without). A malformed address is "", because its userinfo
// cannot be safely separated. Requests still go through the address
// itself; only what is shown of it goes through here.
func Redact(raw string) string {
	u, err := Parse(raw)
	if err != nil {
		return ""
	}
	if u.User == nil {
		return raw
	}
	u.User = nil
	address := u.String()
	if !strings.Contains(raw, "://") {
		address = strings.TrimPrefix(address, "http://")
	}
	return address
}

// fromEnv is the proxy the environment names for u: HTTPS_PROXY or
// HTTP_PROXY as Go reads them, else ALL_PROXY (curl's, which Go doesn't
// read: a shell with only ALL_PROXY=socks5://… set has curl go through it,
// and magpie, its updates among its requests, too). NO_PROXY is kept for
// it as well.
func fromEnv(u *url.URL) (*url.URL, error) {
	if p, err := http.ProxyFromEnvironment(&http.Request{URL: u}); p != nil || err != nil {
		return p, err
	}
	all := envOf("ALL_PROXY", "all_proxy")
	if all == "" || noProxy(u.Hostname(), envOf("NO_PROXY", "no_proxy")) {
		return nil, nil
	}
	return Parse(all)
}

func envOf(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// noProxy matches host against NO_PROXY as curl does: "*" for every host,
// else entries apart by commas, each the host or a domain it is under
// (example.com and .example.com both take api.example.com); a port on an
// entry is ignored. Loopback is never proxied anyway.
func noProxy(host, list string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" || loopback(host) {
		return true
	}
	for _, e := range strings.Split(list, ",") {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "*" {
			return true
		}
		if h, _, err := net.SplitHostPort(e); err == nil {
			e = h
		}
		e = strings.TrimPrefix(strings.TrimPrefix(e, "*"), ".")
		if e != "" && (host == e || strings.HasSuffix(host, "."+e)) {
			return true
		}
	}
	return false
}

// Proxy is the system's proxy: one address, and the hosts that skip it.
// HTTP and SOCKS are the system's entries for plain http:// requests and
// for SOCKS, each alone, for a client that reads them so (Codex's reqwest
// takes macOS' HTTP entry and nothing else for an http:// URL).
type Proxy struct {
	URL    string
	HTTP   string
	SOCKS  string
	Bypass []string
}

var sysCache struct {
	sync.Mutex
	at     time.Time // when the last read ended; zero: nothing read yet
	p      Proxy
	failed bool // the last read failed, so p is from one before it
	// reading is closed when the read under way, begun at since, ends;
	// nil while none is
	reading chan struct{}
	since   time.Time
}

// How long a system proxy read stands: a proxy that is set, 15 seconds;
// none, 2. magpie started at login comes up before the proxy app does
// (#1518), and its requests went direct for up to 15 seconds after the
// proxy app had set the system's proxy. A request waits for a read until
// readWait after the read began, then takes what was read before: a
// scutil that never answered held every request that asked for the
// system's proxy for as long as it hung (#3421).
var (
	systemKeep = 15 * time.Second
	noneKeep   = 2 * time.Second
	readWait   = 2 * time.Second
	// A proxy on loopback can carry an offline test to a real vendor
	// without dialing any address that Hold refuses (#11244).
	readSystem = func() (Proxy, bool) {
		if netguard.Holding() {
			return Proxy{}, true
		}
		return system()
	}
)

// System reads the system proxy, at most every 15 seconds while one is
// set and every 2 while none is. One read runs at a time, outside the
// lock. A read that fails keeps what was read before, and the one after
// it holds nobody.
func System() Proxy {
	sysCache.Lock()
	keep := systemKeep
	if sysCache.p.URL == "" {
		keep = noneKeep
	}
	if !sysCache.at.IsZero() && time.Since(sysCache.at) <= keep {
		p := sysCache.p
		sysCache.Unlock()
		return p
	}
	if sysCache.reading == nil {
		sysCache.reading, sysCache.since = make(chan struct{}), time.Now()
		go refreshSystem(sysCache.reading)
	}
	var wait time.Duration
	if sysCache.at.IsZero() || !sysCache.failed {
		wait = time.Until(sysCache.since.Add(readWait))
	}
	done := sysCache.reading
	sysCache.Unlock()
	if wait > 0 {
		t := time.NewTimer(wait)
		select {
		case <-done:
		case <-t.C:
		}
		t.Stop()
	}
	sysCache.Lock()
	defer sysCache.Unlock()
	return sysCache.p
}

// refreshSystem reads the system proxy into sysCache, then closes done.
// A read that fails keeps what was read before, if anything was.
func refreshSystem(done chan struct{}) {
	p, ok := readSystem()
	sysCache.Lock()
	if ok || sysCache.at.IsZero() {
		sysCache.p = p
	}
	sysCache.at, sysCache.failed, sysCache.reading = time.Now(), !ok, nil
	sysCache.Unlock()
	close(done)
}

func loopback(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// bypassed matches the system's exception list: exact hosts, "*.example.com"
// or ".example.com" suffixes, and "<local>" for dotless names.
func bypassed(host string, list []string) bool {
	host = strings.ToLower(host)
	for _, b := range list {
		b = strings.ToLower(strings.TrimSpace(b))
		switch {
		case b == "":
		case b == "<local>":
			if !strings.Contains(host, ".") {
				return true
			}
		case strings.HasPrefix(b, "*."), strings.HasPrefix(b, "."):
			suf := strings.TrimPrefix(b, "*")
			if strings.HasSuffix(host, suf) || host == suf[1:] {
				return true
			}
		case host == b:
			return true
		}
	}
	return false
}

// proxyOf is the proxy t sends req through, nil for none.
func proxyOf(t *http.Transport, req *http.Request) (*url.URL, error) {
	if t.Proxy == nil {
		return nil, nil
	}
	return t.Proxy(req)
}
