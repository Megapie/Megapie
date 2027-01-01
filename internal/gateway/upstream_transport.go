package gateway

import (
	"crypto/tls"

	"io"

	"net/http"

	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yetone/magpie/internal/netproxy"
)

// upstreamTLS is what the gateway's transports dial TLS with: nil, the
// system's roots, but for a test trusting its own server.
var upstreamTLS *tls.Config

// upstreamTransport is the gateway's transport to the vendors: a provider
// with a proxy of its own is sent through a transport kept for that proxy
// (#237), and the ChatGPT backend over HTTP/1.1 (netproxy.HTTP1), a
// streamed turn to it over its WebSocket (codexSocket), as one to a
// Responses provider whose Socket is set is (#5781). Every
// other vendor is spoken HTTP/2 to wherever it offers it. A large body
// whose connection was dropped for a lost ping goes again through a
// transport that does not ping (#3909), and so do the large bodies after
// it for a while (slowFor). A connection a vendor refused a request on
// for where it comes from is not used again (regionFresh). A request that
// finds its kept-alive connection dropped is sent again on a new one
// (replayable). A vendor is given upstreamHeaderWait to begin answering,
// but for a drawing, which an images API answers only once it has drawn:
// it goes through a transport of its own that waits as long as Settings'
// Image generation timeout gives it (drawWithin), up to 60 minutes.
func upstreamTransport() http.RoundTripper {
	openAIImages := plainVendorTransport(0)
	netproxy.CalmHTTP2WithPingInterval(openAIImages, openAIImagePingInterval)
	return drawsApart{
		any:          codexSocket{freshAfterRegion(stallGuard{netproxy.Dispatch(vendorTransport(upstreamHeaderWait))})},
		draws:        freshAfterRegion(stallGuard{netproxy.Dispatch(vendorTransport(0))}),
		openAIImages: freshAfterRegion(stallGuard{netproxy.Dispatch(openAIImages)}),
		uploads:      codexSocket{freshAfterRegion(stallGuard{netproxy.Dispatch(uploadTransport(upstreamHeaderWait))})},
	}
}

// upstreamHeaderWait is how long a vendor is given to begin answering a
// request that isn't a drawing.
var upstreamHeaderWait = 10 * time.Minute

var openAIImagePingInterval = 25 * time.Second

// uploadBytes is the body size from which a request goes to a vendor over
// a connection the read-idle ping does not watch: on an uplink under about
// 3KB/s a body this big is still being delivered when the ping is due
// (netproxy.PingAfter), and the ping's answer can only come back after the
// last byte, behind the body it was queued behind (netproxy.PingWait after
// it). #3909 sent a 175k-token turn, ~680KB, on a 2-10KB/s uplink.
var uploadBytes int64 = 64 << 10

// uploadStall is how long a request's write may put no bytes on its
// connection before that connection is given up on: what the read-idle
// ping cannot tell apart from a body still being delivered.
var uploadStall = time.Minute

// vendorTransport is a transport to the vendors that gives one wait to
// begin answering, none for 0: the request's context then bounds it.
// A silent HTTP/2 connection is pinged and dropped (#2843), by a health
// check that doesn't ping a vendor still thinking into ending the
// connection (netproxy.CalmHTTP2).
func vendorTransport(wait time.Duration) *http.Transport {
	t := plainVendorTransport(wait)
	netproxy.CalmHTTP2(t)
	return t
}

func plainVendorTransport(wait time.Duration) *http.Transport {
	return &http.Transport{
		Proxy:                 netproxy.Func,
		ResponseHeaderTimeout: wait,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		ForceAttemptHTTP2:     true,
		TLSClientConfig:       upstreamTLS,
	}
}

// uploadTransport is vendorTransport for a request whose body may still be
// under way when the connection has had no frame for a while: an HTTP/2
// ping is written behind that body's own DATA, so its answer comes only
// after the last byte a slow uplink is still delivering, and the health
// check closed a connection that was working (#3909). No ping here; a
// write that moves no bytes ends the connection (WriteByteTimeout), and a
// vendor that never begins answering is ended by the response header wait.
func uploadTransport(wait time.Duration) *http.Transport {
	t := plainVendorTransport(wait)
	t.HTTP2 = &http.HTTP2Config{WriteByteTimeout: uploadStall}
	return t
}

// uploading says r's body can outlast the vendor's silence: one of a
// length nobody stated (written as it is read), or one over uploadBytes.
func uploading(r *http.Request) bool {
	return r.Body != nil && r.Body != http.NoBody &&
		(r.ContentLength < 0 || r.ContentLength >= uploadBytes)
}

type drawsApart struct {
	any, draws, openAIImages, uploads http.RoundTripper
}

func (t drawsApart) RoundTrip(r *http.Request) (*http.Response, error) {
	if _, ok := drawWaitOf(r.Context()); ok {
		if t.openAIImages != nil && strings.EqualFold(r.URL.Hostname(), "api.openai.com") {
			switch r.URL.Path {
			case "/v1/images/generations", "/v1/images/edits":
				return t.openAIImages.RoundTrip(r)
			}
		}
		return t.draws.RoundTrip(r)
	}
	if uploading(r) && t.uploads != nil {
		return t.uploads.RoundTrip(r)
	}
	return t.any.RoundTrip(r)
}

// Older request logs used this marker for a connection closed during upload.
const closedUnsentWords = "closed before sent"

// regionFresh drops the kept-alive connections of next once a vendor has
// refused a request on one of them for where it comes from (regionWords):
// Google's 400 "User location is not supported for the API use." is
// decided per connection by the edge it reached, and the next request on
// that connection, whatever account it carries, was refused the same,
// while a new connection, to another edge, was answered (#5182, ggdayup:
// every Antigravity account of a pool refused within 10s on one reused
// connection, a new one answered 12s later). The refused reply's body is
// watched as it is read; when it ends, the idle connections are closed,
// so the try after it dials a new one. A connection another request is
// still reading at that moment is left to finish, and dropped before the
// next request through next instead (pending), if it is idle by then.
type regionFresh struct {
	next    http.RoundTripper
	pending *atomic.Bool
}

func freshAfterRegion(next http.RoundTripper) regionFresh {
	return regionFresh{next: next, pending: new(atomic.Bool)}
}

func (t regionFresh) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.pending.CompareAndSwap(true, false) {
		t.CloseIdleConnections()
	}
	res, err := t.next.RoundTrip(r)
	if err != nil || res.StatusCode < 400 || res.Body == nil || res.Body == http.NoBody {
		return res, err
	}
	res.Body = &regionWatch{ReadCloser: res.Body, t: t}
	return res, nil
}

// CloseIdleConnections closes next's, where it keeps any.
func (t regionFresh) CloseIdleConnections() {
	if c, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// regionWatchBytes is how much of a failed reply's body regionWatch keeps
// to read the refusal's words from: an error's words come first.
const regionWatchBytes = 8 << 10

// regionWatch is a failed reply's body, its first bytes kept: once it is
// read to its end or closed, a region refusal in them has the
// connections dropped (regionFresh).
type regionWatch struct {
	io.ReadCloser
	t                regionFresh
	mu               sync.Mutex
	head             []byte
	checked, refused bool
}

func (b *regionWatch) check() bool {
	if !b.checked {
		b.refused = regionWords.Match(wordsOf(b.head))
		b.head = nil
		b.checked = true
	}
	return b.refused
}

func (b *regionWatch) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	if room := regionWatchBytes - len(b.head); !b.checked && room > 0 && n > 0 {
		b.head = append(b.head, p[:min(n, room)]...)
	}
	if err == io.EOF && b.check() {
		// HTTP/1.1 puts the connection back as the body ends, before any
		// Close: the next request through the transport finds it gone
		b.t.pending.Store(true)
	}
	return n, err
}

func (b *regionWatch) Close() error {
	err := b.ReadCloser.Close()
	b.mu.Lock()
	refused := b.check()
	b.refused = false
	b.mu.Unlock()
	if refused {
		// the stream is over once Close returns: its connection is idle,
		// unless another request is on it
		b.t.pending.Store(true)
		b.t.CloseIdleConnections()
	}
	return err
}
