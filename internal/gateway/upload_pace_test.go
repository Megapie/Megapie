package gateway

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// slowLink is a way to a vendor whose upload goes at rate bytes a second and
// whose download is free: a connection to it is relayed to to.
type slowLink struct {
	ln   net.Listener
	rate int

	mu   sync.Mutex
	up   int64 // bytes it took up
	open []net.Conn
	shut bool
}

func newSlowLink(t *testing.T, to string, rate int) *slowLink {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &slowLink{ln: ln, rate: rate}
	var open sync.WaitGroup
	t.Cleanup(func() {
		ln.Close()
		// the gateway keeps its connection for the next request
		p.mu.Lock()
		p.shut = true
		for _, c := range p.open {
			c.Close()
		}
		p.mu.Unlock()
		open.Wait()
	})
	open.Add(1)
	go func() {
		defer open.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.(*net.TCPConn).SetReadBuffer(64 << 10)
			v, err := net.Dial("tcp", to)
			if err != nil {
				c.Close()
				continue
			}
			p.mu.Lock()
			p.open = append(p.open, c, v)
			if p.shut {
				c.Close()
				v.Close()
			}
			p.mu.Unlock()
			open.Add(2)
			go func() { defer open.Done(); io.Copy(c, v); c.Close(); v.Close() }()
			go func() {
				defer open.Done()
				defer c.Close()
				defer v.Close()
				buf := make([]byte, 8<<10)
				free := time.Now()
				for {
					n, err := c.Read(buf)
					if n > 0 {
						p.mu.Lock()
						p.up += int64(n)
						p.mu.Unlock()
						if now := time.Now(); free.Before(now) {
							free = now
						}
						free = free.Add(time.Duration(float64(n) / float64(p.rate) * float64(time.Second)))
						time.Sleep(time.Until(free))
						if _, werr := v.Write(buf[:n]); werr != nil {
							return
						}
					}
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	return p
}

// localProxy is a proxy program on this computer: CONNECT, and what comes
// goes on as its own buffers let it. Those are of a set size: Linux grows
// them until they hold all of a 6 MB body, which then tells no pace
// (#11518).
func localProxy(t *testing.T) *url.URL {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var open sync.WaitGroup
	var mu sync.Mutex
	var conns []net.Conn
	shut := false
	keep := func(c net.Conn) {
		mu.Lock()
		defer mu.Unlock()
		conns = append(conns, c)
		if shut {
			c.Close()
		}
	}
	t.Cleanup(func() {
		ln.Close()
		// An HTTP/2 connection whose last stream isn't put away yet is no
		// idle one to the client's CloseIdleConnections: it stays open for
		// the client's 90 s.
		mu.Lock()
		shut = true
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
		open.Wait()
	})
	open.Add(1)
	go func() {
		defer open.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			keep(c)
			open.Add(1)
			go func() {
				defer open.Done()
				defer c.Close()
				c.(*net.TCPConn).SetReadBuffer(64 << 10)
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				v, err := net.Dial("tcp", req.Host)
				if err != nil {
					return
				}
				defer v.Close()
				keep(v)
				v.(*net.TCPConn).SetWriteBuffer(64 << 10)
				io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
				open.Add(1)
				go func() { defer open.Done(); io.Copy(c, v); c.Close() }()
				io.Copy(v, br)
				v.Close()
			}()
		}
	}()
	return &url.URL{Scheme: "http", Host: ln.Addr().String()}
}

// uploadOnce sends a body of size bytes over rt to the vendor at addr and
// gives its timing, when it was written and when the vendor had it all
// (got), in ms from its connection.
func uploadOnce(t *testing.T, rt http.RoundTripper, addr string, size int, got *atomic.Int64) (n TryNet, wrote, up float64) {
	t.Helper()
	var nt netTrace
	ctx := nt.track(context.Background())
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+addr+"/", bytes.NewReader(make([]byte, size)))
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	res, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	written := nt.written()
	last := written.last
	return *written.timing(began, 0), last.wrote.Sub(last.gotConn).Seconds() * 1000, float64(got.Load()-last.gotConn.UnixNano()) / 1e6
}

// cheez_ai on X: requests felt slow while the log's first token and
// output speed looked right; it was the upload. A request counts as
// written once the connection's buffers have it, a local proxy's among
// them, and what they still held went up in what was told as the vendor's
// wait. A large body's own pace tells how fast it went up, and so how
// long, over HTTP/1.1 and HTTP/2, directly and through a proxy on this
// computer. A small one tells nothing.
func TestUploadPaceIsTheWaysUp(t *testing.T) {
	const think = 400 * time.Millisecond
	for _, h2 := range []bool{false, true} {
		for _, proxied := range []bool{false, true} {
			t.Run(fmt.Sprintf("h2=%v proxy=%v", h2, proxied), func(t *testing.T) {
				t.Parallel()
				var got atomic.Int64
				vendor := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					io.Copy(io.Discard, r.Body)
					got.Store(time.Now().UnixNano())
					time.Sleep(think)
				}))
				vendor.EnableHTTP2 = h2
				vendor.StartTLS()
				t.Cleanup(vendor.Close)
				pool := x509.NewCertPool()
				pool.AddCert(vendor.Certificate())
				way := newSlowLink(t, vendor.Listener.Addr().String(), 2<<20)
				tr := plainVendorTransport(time.Minute)
				tr.Proxy = nil
				if proxied {
					tr.Proxy = http.ProxyURL(localProxy(t))
				}
				tr.TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: "127.0.0.1"}
				// The client's own send buffer has a set size too. NOT
				// covered by a green run: a real one on Linux can grow while
				// the body goes out, what it grew by counts as gone up, and
				// the pace reads too high (#11523: 3.1 MB/s told where 1.7
				// went, on ubuntu CI). The gateway sets no size.
				tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
					c, err := (&net.Dialer{}).DialContext(ctx, network, addr)
					if err != nil {
						return nil, err
					}
					c.(*net.TCPConn).SetWriteBuffer(64 << 10)
					return c, nil
				}
				t.Cleanup(tr.CloseIdleConnections)
				rt := stallGuard{tr}
				addr := way.ln.Addr().String()

				if n, _, _ := uploadOnce(t, rt, addr, 100<<10, &got); n.Up != 0 {
					t.Errorf("a body the buffers took whole tells a pace: %+v", n)
				}
				n, wrote, up := uploadOnce(t, rt, addr, 6<<20, &got)
				t.Logf("up %.0f ms, written after %.0f: %+v", up, wrote, n)
				if real := (6 << 20) / up * 1000; n.Up < real*0.6 || n.Up > real*1.7 {
					t.Errorf("pace %.0f, the body went up at %.0f", n.Up, real)
				}
				// nearer to the truth than its writing, and nothing is lost
				// between it and the vendor's wait. By how much is the
				// computer's to say: a way slower after the write than
				// during it left 61% of the difference untold (#11518).
				// Without the pace it is all of it.
				if up-n.Send > (up-wrote)*0.85 || n.Send > up*1.4 {
					t.Errorf("sending %.0f ms, it took %.0f, written after %.0f", n.Send, up, wrote)
				}
				if whole := up + float64(think.Milliseconds()); n.Send+n.Wait < whole-5 {
					t.Errorf("sending %.0f and waiting %.0f lose some of %.0f", n.Send, n.Wait, whole)
				}
			})
		}
	}
}

// What a body tells, moment by moment: only what the buffers took between
// two waits counts, not what filled them first, nor a wait too short or
// few bytes.
func TestUploadPaceOfABody(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	type step struct{ kb, ms int } // a chunk, and how long the connection took it
	run := func(steps ...step) float64 {
		var b upPace
		ms := 0
		for i, s := range steps {
			b.handed(s.kb<<10, at(ms))
			ms += s.ms
			if i < len(steps)-1 {
				b.took(at(ms))
			}
		}
		return b.rate(at(ms))
	}
	for _, c := range []struct {
		name  string
		steps []step
		want  float64 // KB/s
	}{
		{"the buffers took it whole", []step{{800, 0}, {800, 0}}, 0},
		{"one wait, no pace yet", []step{{1000, 500}, {30, 0}}, 0},
		{"a megabyte into them, then the way's 500 a second", []step{{1000, 500}, {250, 500}, {250, 500}, {200, 0}}, 500},
		{"its last chunk waited too", []step{{1000, 500}, {500, 1000}}, 500},
		{"too few bytes between", []step{{1000, 500}, {100, 200}}, 0},
		{"too short a time between", []step{{1000, 500}, {4000, 20}}, 0},
	} {
		if got := run(c.steps...) / 1024; math.Abs(got-c.want) > 0.5 {
			t.Errorf("%s: %.1f KB/s, want %.0f", c.name, got, c.want)
		}
	}
}
