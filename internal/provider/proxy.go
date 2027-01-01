package provider

import (
	"context"

	"strings"

	"github.com/yetone/magpie/internal/netproxy"
)

// Via scopes TLS, HTTP, socket and DNS settings to this provider.
func (p *Provider) Via(ctx context.Context) context.Context {
	ctx = netproxy.WithoutProvider(ctx)
	if p.InsecureTLS && p.TakesInsecureTLS() {
		ctx = netproxy.WithUncheckedTLS(ctx, p.UncheckedHosts()...)
	}
	if p.HTTP1 && p.TakesHTTP1() {
		ctx = netproxy.WithHTTP1(ctx, p.UncheckedHosts()...)
	}
	if len(p.Resolve) > 0 && p.TakesResolve() {
		ctx = netproxy.WithResolve(ctx, p.Resolve)
	}
	if roots := p.failoverRoots(); len(roots) > 1 {
		ctx = netproxy.WithFailover(ctx, roots...)
		if p.IsRemoteMagpie() {
			// a provider of the user's own is sent to the addresses they gave it
			ctx = netproxy.WithVouch(ctx, p.vouch())
		}
	}
	cert, key, ca := p.ClientCert, p.ClientKey, p.ServerCA
	if !p.TakesClientCert() {
		cert, key, ca = "", "", ""
	}
	if cert != "" || ca != "" || p.ServerPin != "" {
		if hosts := p.PinHosts(); len(hosts) > 0 {
			ctx = netproxy.WithClientCert(ctx, cert, key, ca, p.ServerPin, hosts...)
		}
	}
	return withSocket(ctx, *p)
}

func storedPicks(id string) (*Provider, bool) {
	for _, p := range storedProviders() {
		if p.ID == id {
			return p, true
		}
	}
	return &notStored, false
}

// notStored is what storedPicks answers for an id providers.json has
// nothing of. Read only, as what it answers for any other is.
var notStored Provider

func accountKey(user string) string { return strings.ToLower(strings.TrimSpace(user)) }
