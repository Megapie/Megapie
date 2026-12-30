package insights

import (
	"cmp"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
)

type instance struct {
	contexts  map[string]map[string]int
	Names     []string       `json:"names"`
	ID        string         `json:"id"`
	Host      string         `json:"host"`
	Models    []string       `json:"models"`
	Providers []string       `json:"providers"`
	Off       bool           `json:"off"`
	Limits    map[string]int `json:"limits,omitempty"`
	Active    []request      `json:"active,omitempty"`
	Running   int            `json:"running"`
	Waiting   int            `json:"waiting"`
}

func endpoint(p provider.Provider) (string, string) {
	if p.IsRemoteMagpie() {
		return "", ""
	}
	raw := cmp.Or(p.Chat, p.Responses, p.Anthropic, p.Gemini, p.BaseAPI)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Hostname() == "" {
		return "", ""
	}
	h := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	host := net.JoinHostPort(h, port)
	return u.Scheme + "://" + host, host
}

func instances() ([]instance, error) {
	ps, err := provider.Stored()
	if err != nil {
		return nil, err
	}
	return group(ps), nil
}

func group(ps []provider.Provider) []instance {
	nodes := []instance{}
	index := map[string]int{}
	for _, p := range ps {
		addr, host := endpoint(p)
		if addr == "" {
			continue
		}
		i, ok := index[addr]
		if !ok {
			i = len(nodes)
			index[addr] = i
			nodes = append(nodes, instance{ID: addr, Host: host, Off: true, Limits: map[string]int{}})
		}
		n := &nodes[i]
		if len(p.Contexts) > 0 {
			if n.contexts == nil {
				n.contexts = map[string]map[string]int{}
			}
			n.contexts[p.ID] = p.Contexts
		}
		n.Providers = append(n.Providers, p.ID)
		n.Names = append(n.Names, cmp.Or(p.DisplayName, p.Name, p.ID))
		n.Off = n.Off && p.Off
		if !p.Off && p.MaxConcurrency != nil && *p.MaxConcurrency > 0 {
			n.Limits[p.ID] = *p.MaxConcurrency
		}
		for _, model := range p.Models {
			if !slices.Contains(n.Models, model) {
				n.Models = append(n.Models, model)
			}
		}
	}
	return nodes
}

func (n instance) owns(providerID, host string) bool {
	return slices.Contains(n.Providers, providerID) && (host == "" || host == n.Host || host == n.ID || strings.TrimSuffix(n.Host, ":80") == host || strings.TrimSuffix(n.Host, ":443") == host)
}

func live(gw *gateway.Server, nodes []instance) any {
	if gw == nil {
		return map[string]any{"nodes": nodes, "offline": true}
	}
	attach(nodes, gw.Activity(), gw.Lanes())
	return map[string]any{"nodes": nodes}
}

func attach(nodes []instance, active []gateway.Activity, lanes map[string]gateway.Lane) {
	byProvider := make(map[string]*instance, len(nodes))
	for i := range nodes {
		n := &nodes[i]
		for _, id := range n.Providers {
			byProvider[id] = n
			if l := lanes[id]; l.Limit > 0 {
				n.Limits[id] = l.Limit
			}
		}
	}
	for _, a := range active {
		n := byProvider[a.Provider]
		if n == nil {
			continue
		}
		x := request{
			ID: a.Route, Provider: a.Provider, Model: a.TargetModel, Agent: a.Agent,
			MS: a.Millis, At: a.Started.UnixMilli(), Waiting: a.Waiting(),
			Key: a.CallerKey, Member: a.CallerKeyName, TTFT: a.TTFT, Output: a.EstTok,
		}
		if a.LiveMs > 0 {
			x.Speed = float64(a.EstTok) * 1000 / float64(a.LiveMs)
		}
		if x.Waiting {
			n.Waiting++
		} else {
			n.Running++
		}
		n.Active = append(n.Active, x)
	}
}
