package gateway

import (
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/mcpauth"
	"github.com/yetone/magpie/internal/netproxy"
	"github.com/yetone/magpie/internal/usage"
)

// mcpClient relays the agents' requests to a remote MCP server magpie is
// signed in to. It has no timeout: a GET's event stream stays open for as
// long as the agent keeps it.
var mcpClient = &http.Client{Transport: mcpTransport(nil)}

// mcpTransport sends the relay's requests, a body that stops moving over
// HTTP/2 given up like every upstream's (stallGuard). tc is the TLS config
// to trust, nil for the system's.
func mcpTransport(tc *tls.Config) http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = tc
	t.Proxy = netproxy.Func
	t.ResponseHeaderTimeout = 2 * time.Minute
	return stallGuard{netproxy.Dispatch(t)}
}

// mcpHop are the headers a relay doesn't pass on.
var mcpHop = map[string]bool{
	"Authorization": true, "Host": true, "Connection": true, "Keep-Alive": true,
	"Proxy-Authorization": true, "Proxy-Connection": true, "Te": true, "Trailer": true,
	"Transfer-Encoding": true, "Upgrade": true, "Content-Length": true, "Accept-Encoding": true,
	// this magpie's own, never a server's (HubKey)
	HubKeyHeader: true,
}

func mcpHeaders(r *http.Request) http.Header {
	headers := http.Header{}
	for key, values := range r.Header {
		k := http.CanonicalHeaderKey(key)
		if mcpHop[k] || proxyIdentity(k) || k == "Cookie" || k == "Referer" ||
			strings.HasPrefix(k, "Sec-") || strings.HasPrefix(k, "X-Magpie-") {
			continue
		}
		if !slices.ContainsFunc(values, func(v string) bool { return gatewayKeyIn(k, v) }) {
			headers[k] = values
		}
	}
	return headers
}

func gatewayKeyIn(k, v string) bool {
	v = strings.TrimSpace(v)
	if len(v) > 7 && strings.EqualFold(v[:7], "Bearer ") {
		v = strings.TrimSpace(v[7:])
	}
	if v == "" {
		return false
	}
	if access.Named(v) || strings.HasPrefix(v, localKeyPrefix) {
		return true
	}
	if !strings.HasSuffix(k, "-Key") && !strings.HasSuffix(k, "-Token") {
		return false
	}
	if _, ok := OwnToken(v); ok {
		return true
	}
	if k != "X-Api-Key" && k != "X-Goog-Api-Key" {
		return false
	}
	_, ok := access.Authenticate(v)
	return ok
}

// runMCP starts a command the user gave their agents, and no other machine, and no web page (one
// posting a form, or of a name pointed at 127.0.0.1), may have it started.
func (srv *Server) runMCP(w http.ResponseWriter, r *http.Request) {
	if !local(r) || r.Header.Get("Origin") != "" || !loopbackHost(r.Host) {
		http.Error(w, "MegaPie runs the Library's MCP servers for the agents on this computer alone", http.StatusForbidden)
		return
	}
	if srv.Library == nil {
		http.Error(w, "MegaPie runs no MCP server here", http.StatusNotFound)
		return
	}
	// a gateway key held to some MCP servers or tools (access.Key.MCP)
	w, r, done, ok := mcpKeyGuard(w, r, r.PathValue("name"))
	if !ok {
		return
	}
	defer done()
	w, r, end, ok := srv.mcpFillDefaults(w, r, r.PathValue("name"))
	if !ok {
		return
	}
	defer end()
	// from this computer, by the check above
	r = r.WithContext(WithHubVisitor(r.Context(), HubVisitor{Guest: heldKey(access.Caller(r.Context()))}))
	srv.Library.ServeRun(w, r, r.PathValue("name"))
}

// mcpProxy is /mcp/<server>: a remote MCP server magpie signed in to once,
// for every agent the Library gives it to (#615). The agent speaks to it as
// to the server itself (streamable HTTP: a POST answered with JSON or an
// event stream, a GET's event stream, a DELETE that ends the session, with
// Mcp-Session-Id), and magpie sends it on with its own token, renewing it
// when it runs out or the server says it has.
func (s *Server) mcpProxy(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !local(r) && !sharedWith(r) {
		http.Error(w, "MegaPie lends its MCP sign-ins to another machine only when MegaPie is shared on the local network and the request carries its API key", http.StatusForbidden)
		return
	}
	// a web page can make the browser send a request here too (a form, or
	// a hostname of its own pointed at 127.0.0.1), and magpie would carry
	// it to the server with the user's sign-in; agents send no Origin and
	// name this computer, as the MCP spec has servers check
	if r.Header.Get("Origin") != "" || !sharedWith(r) && !loopbackHost(r.Host) {
		http.Error(w, "MegaPie lends its MCP sign-ins to agents, not to web pages", http.StatusForbidden)
		return
	}
	// Streamable HTTP's messages are POSTed, and a POST's body is what the
	// checks below read: a tools/call as another method's body went to the
	// server unread.
	switch r.Method {
	case http.MethodPost:
	case http.MethodGet, http.MethodHead, http.MethodDelete:
		r.Body, r.ContentLength = http.NoBody, 0
	default:
		w.Header().Set("Allow", "GET, HEAD, POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// a gateway key held to some MCP servers or tools (access.Key.MCP)
	w, r, done, held := mcpKeyGuard(w, r, name)
	if !held {
		return
	}
	defer done()
	w, r, end, read := s.mcpFillDefaults(w, r, name)
	if !read {
		return
	}
	defer end()
	rec, ok := mcpauth.Get(name)
	if !ok {
		http.Error(w, "MegaPie isn't signed in to an MCP server called "+name+": sign in to it in MegaPie's Library", http.StatusNotFound)
		return
	}
	// a body cut at the limit would go to the server as a shorter message
	body, ok := readMCPBody(w, r, 32<<20)
	if !ok {
		return
	}
	target, err := url.Parse(rec.URL)
	if err != nil {
		http.Error(w, "the server's URL isn't one: "+err.Error(), http.StatusBadGateway)
		return
	}
	token, err := mcpauth.Token(r.Context(), name)
	if err != nil {
		mcpRefused(w, name, err)
		return
	}
	headers := mcpHeaders(r)
	send := func(token string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header = headers.Clone()
		req.Header.Set("Authorization", "Bearer "+token)
		if body == nil {
			req.ContentLength = 0
		}
		return mcpClient.Do(req)
	}
	resp, err := send(token)
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		fresh, rerr := mcpauth.Renew(r.Context(), name, token)
		if rerr != nil {
			mcpRefused(w, name, rerr)
			return
		}
		resp, err = send(fresh)
		if err == nil && resp.StatusCode == http.StatusUnauthorized {
			// a token just renewed and refused all the same: the sign-in
			// has run out, as the Library then says (新v学员 on Discord)
			mcpauth.Rejected(name, fresh)
		}
	}
	if err != nil {
		if r.Context().Err() == nil {
			log.Printf("mcp %s: %v", name, err)
		}
		http.Error(w, "couldn't reach the MCP server "+name+": "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		// the agent would start a sign-in of its own, at magpie's address
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		mcpRefused(w, name, mcpauth.ErrExpired)
		return
	}
	relayHeaders(w.Header(), resp, func(k string) bool {
		return mcpHop[k] || k == "Www-Authenticate"
	})
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	// an event stream's headers go at once: a GET's stream may send nothing
	// until the server has something to say, and net/http holds the headers
	// until the first byte, while a client such as agy's waits on them to
	// finish connecting (wjhwjhn, #7744)
	if flusher != nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type"))), "text/event-stream") {
		flusher.Flush()
	}
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

// mcpRefused answers an agent whose request magpie has no token for. It is
// not a 401, which would set the agent signing in itself.
func mcpRefused(w http.ResponseWriter, name string, err error) {
	status := http.StatusBadGateway
	msg := err.Error()
	if errors.Is(err, mcpauth.ErrExpired) || errors.Is(err, mcpauth.ErrNotSignedIn) {
		msg = "MegaPie's sign-in to the MCP server " + name + " has run out: sign in to it again in MegaPie's Library"
	}
	// a renewal the server rate-limited: the agent is told how long to
	// wait, and that the sign-in stands (#7451)
	var rl *mcpauth.RateLimitError
	if errors.As(err, &rl) {
		status = http.StatusTooManyRequests
		w.Header().Set("Retry-After", strconv.Itoa(int(rl.Wait()/time.Second)))
		msg = "the MCP server " + name + ": " + msg
	}
	var unavailable *mcpauth.RenewalUnavailableError
	if errors.As(err, &unavailable) {
		status = http.StatusServiceUnavailable
		w.Header().Set("Retry-After", strconv.Itoa(int(unavailable.Wait()/time.Second)))
		msg = "the MCP server " + name + ": " + msg
	}
	http.Error(w, msg, status)
}

// loopbackHost: a Host header naming this computer, localhost or a loopback
// address, with or without a port.
func loopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// RunClient identifies the client on the /mcp/run route given to Codex.
func RunClient(r *http.Request) string {
	id := agentOf(r)
	name := strings.ToLower(strings.TrimSpace(id))
	if strings.HasPrefix(name, "codex") || name == "" || name == "magpie" || name == "other" || name == "go-http-client" || usage.IsLibrary(name) {
		return "codex"
	}
	return id
}
