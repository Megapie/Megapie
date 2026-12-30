package gateway

import (
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
)

func httpsHome(t *testing.T) string {
	t.Helper()
	fresh(t)
	t.Cleanup(ServeSharing())
	t.Setenv("MAGPIE_ADDR", "0.0.0.0:3499")
	t.Setenv(AllowIPsEnv, "")
	t.Setenv(TLSCertEnv, "")
	t.Setenv(TLSKeyEnv, "")
	if err := access.ConfigureLAN(true, false); err != nil {
		t.Fatal(err)
	}
	key, err := access.Update("add-key", access.Change{Name: "Laptop"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := CertStore().CA(); err != nil {
		t.Fatal(err)
	}
	return key
}

func asFrom(addr string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = addr
		next.ServeHTTP(w, r)
	})
}

// serveHTTPSGateway serves the guard over a stub on a listener that sees
// its peers as another computer's (other) or this one's, each request as
// from remote ("" keeps the real loopback peer).
func serveHTTPSGateway(t *testing.T, other bool, remote string) string {
	t.Helper()
	was := fromThisComputer
	fromThisComputer = func(net.Conn) bool { return !other }
	t.Cleanup(func() { fromThisComputer = was })
	srvTLS, err := serverTLS()
	if err != nil {
		t.Fatal(err)
	}
	s := New()
	s.tls = srvTLS
	ln, err := s.listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var h http.Handler = lanGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "served "+r.URL.Path)
	}))
	if remote != "" {
		h = asFrom(remote, h)
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	done := make(chan struct{})
	go func() { defer close(done); srv.Serve(ln) }()
	t.Cleanup(func() { srv.Close(); <-done })
	return ln.Addr().String()
}

func mcall(t *testing.T, c *http.Client, method, url, key string, header ...string) (int, string, error) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader("{}"))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := c.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), nil
}

var httpsRoutes = [][2]string{
	{"GET", "/v1/models"},
	{"POST", "/v1/chat/completions"},
	{"POST", "/v1/messages"},
	{"POST", "/v1/responses"},
	{"GET", "/v1/magpie/quotas"},
	{"POST", "/backend-api/codex/responses"},
	{"GET", "/api/state"},
	{"GET", "/"},
}
