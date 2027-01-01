package netproxy

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/netguard"
	"github.com/yetone/magpie/internal/settings"
)

// freePort is a loopback port nothing listens on, as a closed proxy app's.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

func proxyFor(t *testing.T, raw string) string {
	t.Helper()
	u, _ := url.Parse(raw)
	p, err := For(u)
	if err != nil {
		t.Fatalf("For(%s): %v", raw, err)
	}
	if p == nil {
		return ""
	}
	return p.String()
}

func envVal(env []string, k string) string {
	for _, e := range env {
		if kk, v, ok := strings.Cut(e, "="); ok && kk == k {
			return v
		}
	}
	return ""
}

func TestUnavailableSystemProxyDoesNotGoDirect(t *testing.T) {
	clearProxyEnv(t)
	addr := freePort(t)
	sysCache.p = Proxy{URL: "http://" + addr}
	checkUnavailableSystemProxy(t, addr)
	if err := settings.Save(settings.Settings{Proxy: "direct"}); err != nil {
		t.Fatal(err)
	}
	if got := proxyFor(t, "https://api.example/"); got != "" {
		t.Errorf("direct still uses %q", got)
	}
}

func checkUnavailableSystemProxy(t *testing.T, addr string) {
	t.Helper()
	if got := proxyFor(t, "https://api.example/"); got != "http://"+addr {
		t.Errorf("HTTP bypassed the system proxy: %q", got)
	}
	if got, from := Describe(); got != "http://"+addr || from != "system" {
		t.Errorf("proxy shown %s (%s)", got, from)
	}
	if got := envVal(Env([]string{"PATH=/bin"}), "HTTPS_PROXY"); got != "http://"+addr {
		t.Errorf("CLI bypassed the system proxy: %q", got)
	}
	refused := errors.New("proxy refused the connection")
	var tried []string
	defer netguard.Hold(func(target string) error {
		tried = append(tried, target)
		return refused
	})()
	c := &http.Client{Transport: Dispatch(&http.Transport{Proxy: Func})}
	res, err := c.Get("https://192.0.2.1/")
	if err == nil {
		res.Body.Close()
	}
	if !errors.Is(err, refused) || len(tried) != 1 || tried[0] != addr {
		t.Fatalf("got %v after dialing %v, want one refusal from %s", err, tried, addr)
	}
}

func TestDeadEnvProxyIsKept(t *testing.T) {
	clearProxyEnv(t)
	dead := freePort(t)
	// ALL_PROXY: Go reads HTTPS_PROXY once per process (ProxyFromEnvironment)
	t.Setenv("ALL_PROXY", "http://"+dead)
	if got := proxyFor(t, "https://api.example/"); got != "http://"+dead {
		t.Fatalf("the environment's proxy was gone around: %q", got)
	}
	if env := Env([]string{"HTTPS_PROXY=http://" + dead}); envVal(env, "HTTPS_PROXY") != "http://"+dead {
		t.Fatalf("a CLI's own proxy was taken out: %q", env)
	}
}
