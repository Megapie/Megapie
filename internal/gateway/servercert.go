package gateway

import (
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/certstore"
	"github.com/yetone/magpie/internal/settings"
)

func CertStore() certstore.Store { return certstore.Store{Dir: filepath.Join(settings.Dir(), "mtls")} }

// ownAddress: r is this computer calling one of its own addresses (the
// kernel answers it without the network), not through a proxy.
func ownAddress(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	la, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	tcp, ok := la.(*net.TCPAddr)
	return ip != nil && ok && tcp.IP.Equal(ip) && !proxied(r) && !viaPagePort(r)
}

type tlsServer struct {
	files *certFiles // nil without --tls-cert
}

func (t *tlsServer) config(on bool) *tls.Config {
	if t == nil || t.files == nil && !on {
		return nil
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		// HTTP/1.1 alone, as over plain HTTP: Codex's websocket and the
		// streams' handling hijack the connection
		NextProtos: []string{"http/1.1"},
	}
	if t.files != nil {
		cfg.GetCertificate = localFirst(t.files.get)
	} else {
		cfg.GetCertificate = localFirst(settingsCert)
	}
	return cfg
}

var ownCerts struct {
	sync.Mutex
	key   string
	stamp fileStamp
	made  time.Time
	cert  *tls.Certificate
}

// ownServerCert is a server certificate magpie's CA signs for this
// computer's names and addresses and the name the client dialled (a DDNS
// or Tailscale name): only a client given the CA trusts it, so the name a
// client asks for is the one it gets. Made in memory, and again when the
// names, the addresses or the CA change, or after a day.
func ownServerCert(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	names := []string{"localhost"}
	if h, err := os.Hostname(); err == nil && h != "" {
		h = strings.TrimSuffix(strings.ToLower(h), ".")
		names = append(names, h)
		if !strings.Contains(h, ".") {
			names = append(names, h+".local")
		}
	}
	if hello != nil && hello.ServerName != "" && net.ParseIP(hello.ServerName) == nil {
		names = append(names, strings.ToLower(hello.ServerName))
	}
	slices.Sort(names)
	names = slices.Compact(names)
	ips := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	for _, a := range ownAddrs() {
		if !a.IsLoopback() {
			ips = append(ips, net.IP(a.AsSlice()))
		}
	}
	var key strings.Builder
	key.WriteString(strings.Join(names, ","))
	for _, ip := range ips {
		key.WriteString("|" + ip.String())
	}
	st := CertStore()
	ownCerts.Lock()
	defer ownCerts.Unlock()
	stamp := stampOf(st.CAFile())
	if ownCerts.cert != nil && ownCerts.key == key.String() && ownCerts.stamp == stamp && time.Since(ownCerts.made) < 24*time.Hour {
		return ownCerts.cert, nil
	}
	c, err := st.ServerCert(names, ips)
	if err != nil {
		return nil, errors.New("TLS: MegaPie's CA can't sign a server certificate: " + err.Error())
	}
	ownCerts.key, ownCerts.stamp, ownCerts.made, ownCerts.cert = key.String(), stampOf(st.CAFile()), time.Now(), &c
	return &c, nil
}
