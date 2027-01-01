package provider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/yetone/magpie/internal/netproxy"
)

const claudeTokenHost = "platform.claude.com"

// proxyBroke is the line Claude Code ends `auth login` with when its
// proxy failed the token exchange, as 2.1.337 says it: the proxy closed
// the connection with no answer to the CONNECT (https-proxy-agent's
// words), reset it (a SOCKS-only port, which reads "CONNECT" as a bad
// version), or answered it with anything but 200 (Claude Code's words).
func proxyBroke(line string) (hungUp, refused bool) {
	switch {
	case strings.Contains(line, "Proxy connection ended before receiving CONNECT response"),
		strings.Contains(line, "ECONNRESET"),
		strings.Contains(line, "Socket is closed"),
		strings.Contains(line, "socket connection was closed"):
		return true, false
	case strings.Contains(line, "proxy refused the connection"):
		return false, true
	}
	return false, false
}

// The hints a failed Claude sign-in's line gets after " — ", for the
// card to say what to do (i18n.js HINTS translates them).
const (
	hintProxyHungUp  = "the proxy {proxy} hung up when asked for {host}: it may block that site, need a login, or not be an HTTP proxy. Check your system proxy settings before signing in again"
	hintProxyRefused = "the proxy {proxy} refused to connect to {host}: it may block that site or need a login. Check your system proxy settings before signing in again"
)

// claudeProxySaid is Claude Code's last line of a failed sign-in, with
// what the user can do after it when the line is its proxy failing the
// token exchange: which proxy, the host it was asked for, and the likely
// reasons, so the card says more than https-proxy-agent's words. choice
// is the sign-in's proxy (ProxyOfLogin's, or one picked for it). A line
// about anything else, or a sign-in with no proxy in force, is as said.
func claudeProxySaid(line string) string {
	hungUp, refused := proxyBroke(line)
	if !hungUp && !refused {
		return line
	}
	name, _ := netproxy.Describe()
	if name == "" {
		return line
	}
	hint := hintProxyRefused
	if hungUp {
		hint = hintProxyHungUp
	}
	return line + " — " + strings.NewReplacer("{proxy}", name, "{host}", claudeTokenHost).Replace(hint)
}

// reachSaid is a sign-in's request that got no answer at all, said as
// what it is: magpie couldn't reach the host it went to, and through
// which proxy, rather than Go's `Post "https://…": proxyconnect tcp: …`.
// An answer (a refusal) or anything else is as it was.
func reachSaid(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) || errors.Is(err, context.Canceled) {
		return err
	}
	host := HostOf(ue.URL)
	if host == "" {
		return err
	}
	via := ""
	if name, _ := netproxy.Describe(); name != "" {
		via = " through the proxy " + name
	}
	return fmt.Errorf("MegaPie couldn't reach %s%s: %w", host, via, ue.Err)
}
