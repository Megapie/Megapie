package gui

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/netguard"
)

// The window's own lookups ask netguard.Hold.
func TestLookupsHeld(t *testing.T) {
	var asked []string
	t.Cleanup(netguard.Hold(func(addr string) error { asked = append(asked, addr); return errors.New("held here") }))
	if connectedTo(context.Background(), &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}, &url.URL{Scheme: "http", Host: "proxy.invalid:8080"}) {
		t.Error("connected to a proxy whose name nobody looked up")
	}
	if !slices.Equal(asked, []string{"proxy.invalid"}) {
		t.Errorf("asked about %q", asked)
	}
}
