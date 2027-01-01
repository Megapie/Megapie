package netproxy

import (
	"net"
	"strings"
)

func proxyProblem(address, msg string) string {
	addr := address
	if u, err := Parse(address); err == nil && u.Host != "" {
		addr = u.Host
		if u.Port() == "" {
			addr = net.JoinHostPort(u.Hostname(), map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}[u.Scheme])
		}
	}
	var why string
	switch {
	case strings.Contains(msg, "malformed HTTP"), strings.Contains(msg, "unexpected protocol version"), strings.Contains(msg, "readLoopPeekFailLocked"):
		why = "{addr} answered, but not as this kind of proxy: check whether it is HTTP or SOCKS5"
	case strings.Contains(msg, "first record does not look like a TLS handshake"):
		why = "{addr} doesn't speak TLS: write http:// instead of https://"
	case strings.Contains(msg, "Proxy Authentication Required"), strings.Contains(msg, "HTTP 407"):
		why = "{addr} wants a username and password, or turned these away"
	case strings.Contains(msg, "username/password authentication failed"):
		why = "{addr} turned the username and password away"
	case strings.Contains(msg, "no acceptable authentication methods"):
		why = "{addr} wants a username and password"
	case refused(msg):
		why = "nothing answers at {addr}: check the address and port, and that the proxy is running"
	case strings.Contains(msg, "no such host"):
		why = "the proxy's host name doesn't resolve"
	case strings.Contains(msg, "i/o timeout"), strings.Contains(msg, "deadline exceeded"), strings.Contains(msg, "Client.Timeout"):
		why = "no answer through {addr} in time: check the address, and that a firewall lets MegaPie reach it"
	case strings.Contains(msg, "connection reset"), strings.Contains(msg, "EOF"):
		why = "{addr} hung up: check whether it is HTTP or SOCKS5, and its login"
	default:
		return ""
	}
	return strings.ReplaceAll(why, "{addr}", addr) + " (" + msg + ")"
}

// refused is whether msg is a connection refused: "connection refused" on
// macOS and Linux, and Windows' "No connection could be made because the
// target machine actively refused it" (WSAECONNREFUSED), which magpie on
// Windows read as nothing it knew.
func refused(msg string) bool {
	return strings.Contains(msg, "connection refused") || strings.Contains(msg, "actively refused")
}
