package gateway

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/netproxy"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// seen records the requests a server was sent: through a proxy, the host
// asked for (the request's absolute URL), and the path.
type seen struct {
	mu   sync.Mutex
	name string
	got  []string
}

func (s *seen) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.ReadAll(r.Body)
	host := r.URL.Host // set only on a request sent to a proxy
	if host == "" {
		host = r.Host
	}
	s.mu.Lock()
	s.got = append(s.got, host+r.URL.Path)
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if strings.HasSuffix(r.URL.Path, "/models") {
		io.WriteString(w, `{"object":"list","data":[{"id":"m","object":"model"}]}`)
		return
	}
	io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"from `+s.name+`"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
}

func (s *seen) list() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.got...)
}

func (s *seen) reset() {
	s.mu.Lock()
	s.got = nil
	s.mu.Unlock()
}

func TestProviderProxy(t *testing.T) {
	fresh(t)
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	global, direct := &seen{name: "global proxy"}, &seen{name: "vendor"}
	globalProxy, vendor := httptest.NewServer(global), httptest.NewServer(direct)
	t.Cleanup(globalProxy.Close)
	t.Cleanup(vendor.Close)

	// the vendors are at names no proxy stands in front of (loopback never
	// goes through one): dialled directly, every *.test is the vendor
	var d net.Dialer
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, _, _ := net.SplitHostPort(addr); strings.HasSuffix(host, ".test") {
			addr = vendor.Listener.Addr().String()
		}
		return d.DialContext(ctx, network, addr)
	}
	transport := func() *http.Transport {
		return &http.Transport{Proxy: netproxy.Func, DialContext: dial, ResponseHeaderTimeout: 10 * time.Second}
	}
	defaultTransport := http.DefaultClient.Transport
	http.DefaultClient.Transport = netproxy.Dispatch(transport())
	t.Cleanup(func() { http.DefaultClient.Transport = defaultTransport })

	t.Setenv("ALL_PROXY", globalProxy.URL)
	for _, p := range []provider.Provider{
		{ID: "a", Name: "A", Key: "ka", Models: []string{"m"}, Chat: "http://a.test/v1"},
		{ID: "b", Name: "B", Key: "kb", Models: []string{"m"}, Chat: "http://b.test/v1"},
		{ID: "c", Name: "C", Key: "kc", Models: []string{"m"}, Chat: "http://c.test/v1"},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}

	s := New()
	s.client = &http.Client{Transport: netproxy.Dispatch(transport())}
	for _, mode := range []string{"", "direct", ""} {
		st := settings.Load()
		st.Proxy = mode
		if err := settings.Save(st); err != nil {
			t.Fatal(err)
		}
		by, other := global, direct
		if mode == "direct" {
			by, other = direct, global
		}
		check := func(want string) {
			t.Helper()
			if l := by.list(); len(l) != 1 || l[0] != want {
				t.Fatalf("%s got %v, want [%s]", by.name, l, want)
			}
			if l := other.list(); len(l) != 0 {
				t.Fatalf("%s got %v", other.name, l)
			}
			by.reset()
		}
		for _, id := range []string{"a", "b", "c"} {
			code, body := postAs(t, s, "", `{"model":"`+id+`/m","messages":[{"role":"user","content":"hi"}]}`)
			if code != 200 || !strings.Contains(body, "from "+by.name) {
				t.Fatalf("%s: %d %s", id, code, body)
			}
			check(id + ".test/v1/chat/completions")
			p, err := provider.Find(id)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Fetch(context.Background()); err != nil {
				t.Fatalf("%s's models: %v", id, err)
			}
			check(id + ".test/v1/models")
		}
	}
}
