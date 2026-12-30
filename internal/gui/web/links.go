package web

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/yetone/magpie/internal/gateway"
)

// RunKey hands a run's own key to the version it restarts into, so the
// browser's cookie still opens the page (#111).
const RunKey = "MAGPIE_WEB_RUNKEY"

// webKeyMin is the shortest MAGPIE_WEB_KEY taken: it is all that stands
// between the network and the keys behind the page.
const webKeyMin = 16

// Key is the key the link carries: a new one each run, unless
// MAGPIE_WEB_KEY names one — for a page kept running as a service, which
// browsers then stay signed in to across restarts. fixed says which.
func Key() (key string, fixed bool, err error) {
	if k := os.Getenv(RunKey); k != "" {
		os.Unsetenv(RunKey) // the run's alone, not its children's
		if len(k) == 32 && strings.Trim(k, "0123456789abcdef") == "" && os.Getenv("MAGPIE_WEB_KEY") == "" {
			return k, false, nil
		}
	}
	if k := os.Getenv("MAGPIE_WEB_KEY"); k != "" {
		if err := CheckKey(k); err != nil {
			return "", false, err
		}
		return k, true, nil
	}
	return NewKey(), false, nil
}

// NewKey is a new random key for the page.
func NewKey() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// CheckKey says what is wrong with k as a MAGPIE_WEB_KEY, nil when
// nothing is.
func CheckKey(k string) error {
	if len(k) < webKeyMin {
		return fmt.Errorf("MAGPIE_WEB_KEY is %d characters; it needs at least %d", len(k), webKeyMin)
	}
	// a cookie can't hold a space, ; " \ or a comma: the browser would
	// be sent one that isn't the key, and turned away
	if strings.Trim(k, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~") != "" {
		return errors.New("MAGPIE_WEB_KEY takes letters, digits and - . _ ~ only (openssl rand -hex 16 makes one)")
	}
	return nil
}

// NetworkLinks are the links to the page, served on port, that other
// machines open; key is the link's "/?k=…": PageAt when it names the
// page's address, else MAGPIE_PUBLIC_URL's host (one with a port of its
// own names the host the container's ports are published on, so the page
// is there on its own port) or the gateway's own addresses.
func NetworkLinks(port, key string) []string {
	if u := PageAt(); u != "" {
		return []string{u + key}
	}
	var out []string
	for _, a := range LANAddrs() {
		out = append(out, gateway.Scheme()+"://"+net.JoinHostPort(a, port)+key)
	}
	return out
}

// PageAt is the page's own address behind a reverse proxy, without a
// trailing slash: MAGPIE_WEB_URL, else MAGPIE_PUBLIC_URL when it names a
// proxy, path and all: one with no port (https://magpie.example.com,
// #372), or https while magpie itself serves plain http, where TLS ends
// at a proxy and the port is the proxy's (https://magpie.example.com:666,
// #8014), not one a container publishes. "" otherwise.
func PageAt() string {
	if u := WebURL(); u != "" {
		return u
	}
	u, err := url.Parse(gateway.PublicURL())
	if err != nil || u.Host == "" || (u.Port() != "" && (u.Scheme != "https" || gateway.Scheme() == "https")) {
		return ""
	}
	return strings.TrimRight(u.String(), "/")
}

// MountPath is the escaped public path a reverse proxy strips before
// forwarding requests. A redirect must put it back.
func MountPath() string {
	u, err := url.Parse(PageAt())
	if err != nil {
		return ""
	}
	mount := strings.TrimRight(u.EscapedPath(), "/")
	if strings.HasPrefix(mount, "//") {
		return ""
	}
	return mount
}

// LANAddrs are this computer's addresses on the local network, for the
// links to print when the page is served there: MAGPIE_PUBLIC_URL's host
// when set (in a container, whose own addresses the network can't reach),
// else the gateway's own (gateway.LANHosts), so Settings lists one
// computer's addresses the same way twice.
func LANAddrs() []string {
	if h := gateway.PublicHost(); h != "" {
		return []string{h}
	}
	return gateway.LANHosts()
}

// WebURL is MAGPIE_WEB_URL, magpie web's own address behind a reverse
// proxy (https:// when it names no scheme), without its trailing slash;
// "" when it isn't set or isn't a plain http(s) address.
func WebURL() string {
	v := strings.TrimSpace(os.Getenv("MAGPIE_WEB_URL"))
	if v == "" {
		return ""
	}
	if !strings.Contains(v, "://") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return ""
	}
	return strings.TrimRight(u.String(), "/")
}
