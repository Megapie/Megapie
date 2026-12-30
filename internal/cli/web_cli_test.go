package cli

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

// magpie web on loopback behind a reverse proxy (#1479) prints the proxy's
// link with the key when told the proxy's address, so nobody joins
// "/?k=…" onto it by hand: MAGPIE_WEB_URL, else MAGPIE_PUBLIC_URL with no
// port, or https on a port while magpie serves http (#8014); one with a
// port otherwise names a published Docker port. None without either.
func TestWebProxyLink(t *testing.T) {
	key := "/?k=0123456789abcdef"
	t.Setenv("MAGPIE_WEB_URL", "")
	for _, c := range []struct{ env, want string }{
		{"https://magpie.example.com", "https://magpie.example.com/?k=0123456789abcdef"},
		{"https://magpie.example.com/", "https://magpie.example.com/?k=0123456789abcdef"},
		{"magpie.example.com", "http://magpie.example.com/?k=0123456789abcdef"},
		{"https://example.com/magpie/", "https://example.com/magpie/?k=0123456789abcdef"},
		{"http://192.168.1.20:3425", ""},
		{"https://magpie.example.com:666", "https://magpie.example.com:666/?k=0123456789abcdef"}, // #8014
		{"", ""},
	} {
		t.Setenv("MAGPIE_PUBLIC_URL", c.env)
		if got := proxyLink(key); got != c.want {
			t.Errorf("MAGPIE_PUBLIC_URL=%q: %q, want %q", c.env, got, c.want)
		}
	}
	// the page's own proxy address, when the gateway's is elsewhere
	t.Setenv("MAGPIE_PUBLIC_URL", "https://api.example.com")
	for _, c := range []struct{ env, want string }{
		{"https://magpie.example.com/", "https://magpie.example.com/?k=0123456789abcdef"},
		{"magpie.example.com:8443", "https://magpie.example.com:8443/?k=0123456789abcdef"},
		{"https://magpie.example.com/?x=1", ""},
		{"ftp://magpie.example.com", ""},
	} {
		t.Setenv("MAGPIE_WEB_URL", c.env)
		if got := proxyLink(key); got != c.want {
			t.Errorf("MAGPIE_WEB_URL=%q: %q, want %q", c.env, got, c.want)
		}
	}
}

func TestWebRejectsAnOccupiedDesktopPort(t *testing.T) {
	cliHome(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr := ln.Addr().(*net.TCPAddr)
	if err := os.MkdirAll(settings.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	c := fmt.Sprintf(`{"mode":"local","port":%d,"key":"0123456789abcdef-test"}`, addr.Port)
	if err := os.WriteFile(filepath.Join(settings.Dir(), "web-page.json"), []byte(c), 0600); err != nil {
		t.Fatal(err)
	}
	err = webCmd([]string{"--no-open", "--addr", addr.String()})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprint(addr.Port)) {
		t.Fatalf("expected a bind error for the requested port, got %v", err)
	}
}
