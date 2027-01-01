package netproxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/yetone/magpie/internal/netguard"
)

// connectTLS is what Connect dials TLS with: nil, the system's roots, but
// for a test trusting its own server.
var connectTLS *tls.Config

// Connect opens the connection a request to u, made under ctx, would go
// out on, and closes it without a byte of a request on it: the name
// looked up, the global proxy crossed if used, and TLS made with the
// certificate rules ctx carries. via is the proxy it went out through, nil
// for none: the last one tried when err says none got there. Behind an
// http:// proxy a plain http:// address is asked of the proxy in the
// request itself, so a nil err says only that the proxy took the
// connection (ProxyOnly).
//
// It speaks HTTP/1.1's hello, whatever the host would be spoken to in: an
// HTTP/2 connection begins with bytes of its own. A remote's addresses
// (WithFailover) are tried in turn as a request's are, with no address
// asked to prove itself first (WithVouch), which takes a request.
//
// What it finds out is forgotten, but for a failover group's member that
// took no connection, which goes last for a while as it would after any
// request (memberFailed).
func Connect(ctx context.Context, u *url.URL) (via *url.URL, err error) {
	ctx = context.WithValue(ctx, vouchKey{}, Vouch(nil))
	var made atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		// before the request is written, by the goroutine that writes it
		GotConn: func(httptrace.GotConnInfo) { made.Store(true) },
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	dial := (&net.Dialer{Timeout: 30 * time.Second}).DialContext
	base := &http.Transport{
		Proxy:             Func,
		DisableKeepAlives: true,
		TLSClientConfig:   connectTLS.Clone(),
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if err := netguard.Held(addr); err != nil { // held leaves a dial of one's own alone
				return nil, err
			}
			c, err := dial(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &unsentConn{Conn: c, made: &made}, nil
		},
	}
	http1Only(base)
	d := Dispatch(base).(*dispatch)
	defer d.CloseIdleConnections()
	one := func(r *http.Request) (*http.Response, error) {
		via, _, _ = ForRequest(r)
		return d.send(r)
	}
	res, ok, err := failingOver(req, one)
	if !ok {
		res, err = one(req)
	}
	if res != nil && res.Body != nil {
		res.Body.Close()
	}
	if made.Load() {
		return via, nil
	}
	if err == nil {
		err = errors.New("no connection was made")
	}
	return via, err
}

// ProxyOnly is whether a connection Connect made to u through via says
// only that the proxy is there: it is told where to go by the request.
func ProxyOnly(u, via *url.URL) bool {
	return via != nil && strings.EqualFold(u.Scheme, "http") && (via.Scheme == "http" || via.Scheme == "https")
}

// ConnectError is why Connect's err came about, in words for the user: a
// proxy's failure explained, with no proxy login in it.
func ConnectError(via *url.URL, err error) string {
	msg := proxyError(err)
	// a certificate the host's name doesn't check out against is the
	// host's, whichever proxy carried it
	if via != nil && proxyFault(err) {
		if w := proxyProblem(via.String(), msg); w != "" {
			return w
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			return "through " + via.Host + ": " + msg
		}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return "no answer in time"
	}
	return msg
}

// unsentConn is a connection that carries nothing once it is handed to the
// request it was made for (made): a proxy's CONNECT and TLS go through,
// the request doesn't. Its error is a close of magpie's own, which says
// nothing of the path (v6Conn) nor of the host's TLS (recordError).
type unsentConn struct {
	net.Conn
	made *atomic.Bool
}

func (c *unsentConn) Write(b []byte) (int, error) {
	if c.made.Load() {
		return 0, net.ErrClosed
	}
	return c.Conn.Write(b)
}

func proxyFault(err error) bool {
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	var invalid x509.CertificateInvalidError
	var verify *tls.CertificateVerificationError
	return !errors.As(err, &unknown) && !errors.As(err, &host) && !errors.As(err, &invalid) && !errors.As(err, &verify)
}

// proxyError is err's text with any proxy login in it left out.
func proxyError(err error) string {
	s := err.Error()
	for _, f := range strings.Fields(s) {
		if u, perr := url.Parse(strings.Trim(f, `"',()`)); perr == nil && u.User != nil {
			s = strings.ReplaceAll(s, u.User.String()+"@", "")
		}
	}
	return s
}
