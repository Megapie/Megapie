package gateway

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"

	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/netproxy"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

type chatgptAt struct {
	mu   sync.Mutex
	name string
	got  []string // "<path> <account>"
}

func (c *chatgptAt) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.ReadAll(r.Body)
	acct := r.Header.Get("chatgpt-account-id")
	c.mu.Lock()
	c.got = append(c.got, r.URL.Path+" "+acct)
	c.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/responses"):
		if acct != "acct-3" {
			w.WriteHeader(429)
			io.WriteString(w, `{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached","plan_type":"plus","resets_in_seconds":7200}}`)
			return
		}
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
			`data: {"type":"response.output_text.delta","delta":"pong via `+c.name+`"}`,
			`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`))
	case strings.HasSuffix(r.URL.Path, "/wham/usage"):
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":10,"limit_window_seconds":18000,"reset_after_seconds":600}}}`)
	default:
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"models":[]}`)
	}
}

// saw is the accounts sent a request to a path ending in suffix.
func (c *chatgptAt) saw(suffix string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, g := range c.got {
		if path, acct, _ := strings.Cut(g, " "); strings.HasSuffix(path, suffix) {
			out = append(out, acct)
		}
	}
	return out
}

func (c *chatgptAt) reset() {
	c.mu.Lock()
	c.got = nil
	c.mu.Unlock()
}

func TestAccountProxy(t *testing.T) {
	codexSignedIn(t, "spare@example.com", "third@example.com")
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	global, vendor := &chatgptAt{name: "global"}, &chatgptAt{name: "vendor"}
	var servers []*httptest.Server
	for _, h := range []http.Handler{global, vendor} {
		s := httptest.NewServer(h)
		t.Cleanup(s.Close)
		servers = append(servers, s)
	}
	globalProxy, backend := servers[0], servers[1]
	all := []*chatgptAt{global, vendor}
	resetAll := func() {
		for _, x := range all {
			x.reset()
		}
	}

	// the backend at a name no proxy stands in front of (loopback never
	// goes through one): dialled directly, chatgpt.test is the vendor
	var d net.Dialer
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, _, _ := net.SplitHostPort(addr); strings.HasSuffix(host, ".test") {
			addr = backend.Listener.Addr().String()
		}
		return d.DialContext(ctx, network, addr)
	}
	transport := func() *http.Transport {
		return &http.Transport{Proxy: netproxy.Func, DialContext: dial, ResponseHeaderTimeout: 10 * time.Second}
	}
	defaultTransport := http.DefaultClient.Transport
	http.DefaultClient.Transport = netproxy.Dispatch(transport())
	t.Cleanup(func() { http.DefaultClient.Transport = defaultTransport })
	codexBaseIs(t, "http://chatgpt.test/backend-api/codex")

	t.Setenv("ALL_PROXY", globalProxy.URL)

	s := New()
	s.client = &http.Client{Transport: netproxy.Dispatch(transport())}
	turn := func(pin string) (int, string) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(`{"model":"gpt-5.5","stream":true,"input":"ping"}`))
		req.Header.Set("Authorization", "Bearer chatgpt-token")
		req.Header.Set("chatgpt-account-id", "acct-1")
		if pin != "" {
			req.Header.Set(AccountHeader, pin)
		}
		s.Handler().ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	for i, pin := range []string{"", "spare@example.com", "third@example.com"} {
		code, body := turn(pin)
		if i < 2 && (code != 429 || body != backendOut) || i == 2 && (code != 200 || !strings.Contains(body, "pong via global")) || len(lastRoute(s).Tries) != 1 {
			t.Fatalf("request %d: %d %s", i+1, code, body)
		}
	}
	want := func(what, suffix string, by map[*chatgptAt][]string) {
		t.Helper()
		for _, x := range all {
			if got := sorted(x.saw(suffix)...); !slices.Equal(got, by[x]) {
				t.Fatalf("%s: %s was sent %v, want %v", what, x.name, got, by[x])
			}
		}
	}
	want("turn", "/responses", map[*chatgptAt][]string{global: {"acct-1", "acct-2", "acct-3"}})

	// each account's usage goes the same ways
	usage := func() {
		t.Helper()
		resetAll()
		for _, u := range []string{"me@example.com", "spare@example.com", "third@example.com"} {
			provider.StaleAllowance("codex", u)
		}
		for u, q := range provider.LoginUsage(context.Background(), "codex") {
			if q.Error != "" {
				t.Fatalf("%s's usage: %s", u, q.Error)
			}
		}
	}
	usage()
	want("usage", "/wham/usage", map[*chatgptAt][]string{global: {"acct-1", "acct-2", "acct-3"}})
	st := settings.Load()
	st.Proxy = "direct"
	if err := settings.Save(st); err != nil {
		t.Fatal(err)
	}
	usage()
	want("direct usage", "/wham/usage", map[*chatgptAt][]string{vendor: {"acct-1", "acct-2", "acct-3"}})
}

func sorted(s ...string) []string { slices.Sort(s); return s }

func TestKeyProxy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	restingUntil.Lock()
	restingUntil.m = map[string]time.Time{}
	restingUntil.Unlock()
	type seen struct {
		mu   sync.Mutex
		keys []string
	}
	// each stands in for the vendor, or for a proxy in front of it: it
	// notes the key, and answers k-3 alone
	var global, vendor seen
	var servers []*httptest.Server
	for _, x := range []*seen{&global, &vendor} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.ReadAll(r.Body)
			key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			x.mu.Lock()
			x.keys = append(x.keys, key)
			x.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if key != "k-3" {
				w.WriteHeader(429)
				io.WriteString(w, `{"error":{"type":"rate_limit_error","message":"rate limited"}}`)
				return
			}
			io.WriteString(w, `{"id":"from-`+key+`","choices":[]}`)
		}))
		t.Cleanup(s.Close)
		servers = append(servers, s)
	}
	globalProxy, backend := servers[0], servers[1]
	// the vendor at a name no proxy stands in front of (loopback never goes
	// through one): dialled directly, vendor.test is the backend
	var d net.Dialer
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, _, _ := net.SplitHostPort(addr); strings.HasSuffix(host, ".test") {
			addr = backend.Listener.Addr().String()
		}
		return d.DialContext(ctx, network, addr)
	}
	t.Setenv("ALL_PROXY", globalProxy.URL)
	p := provider.Provider{ID: "relay", Name: "Relay", Chat: "http://vendor.test/v1", Models: []string{"m1"}, Key: "k-1",
		Keys: []provider.KeyAccount{{Key: "k-2"}, {Key: "k-3"}}}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}

	s := New()
	s.client = &http.Client{Transport: netproxy.Dispatch(&http.Transport{Proxy: netproxy.Func, DialContext: dial, ResponseHeaderTimeout: 10 * time.Second})}
	for i, key := range []string{"k-1", "k-2", "k-3"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"relay/m1","messages":[{"role":"user","content":"hi"}]}`))
		if i != 0 {
			req.Header.Set(AccountHeader, provider.KeyID(key))
		}
		s.Handler().ServeHTTP(rec, req)
		if i < 2 && (rec.Code != 429 || rec.Body.String() != `{"error":{"type":"rate_limit_error","message":"rate limited"}}`) || i == 2 && (rec.Code != 200 || !strings.Contains(rec.Body.String(), "from-k-3")) || len(lastRoute(s).Tries) != 1 {
			t.Fatalf("request %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	for _, c := range []struct {
		name string
		x    *seen
		want []string
	}{{"vendor", &vendor, nil}, {"global", &global, []string{"k-1", "k-2", "k-3"}}} {
		if !slices.Equal(c.x.keys, c.want) {
			t.Fatalf("%s proxy was sent %v, want %v", c.name, c.x.keys, c.want)
		}
	}

	if err := provider.RemoveKey("relay", provider.KeyID("k-1")); err != nil {
		t.Fatal(err)
	}
	got, err := provider.Find("relay")
	if err != nil || len(got.KeyList()) != 2 || got.KeyList()[0].ID != provider.KeyID("k-2") {
		t.Fatalf("keys after removing k-1: %v, %v", got, err)
	}
}
