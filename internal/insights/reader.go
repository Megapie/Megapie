// Package insights supplies read-only gateway and usage data to hosted pages.
package insights

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

type Reader struct {
	historyMu   sync.Mutex
	history     *ledger
	metaMu      sync.Mutex
	meta        map[string]archiveMeta
	fields      []string
	metaVersion uint64
}

var metricPath = lazyre.New(`^[a-zA-Z_][a-zA-Z_0-9]{0,63}\.[a-zA-Z_][a-zA-Z_0-9]{0,63}$`)

func (s *Reader) Read(ctx context.Context, gw *gateway.Server, name string, q url.Values, archive bool) (any, error) {
	nodes, err := instances()
	if err != nil {
		return nil, errors.New("cannot read providers")
	}
	if name == "gateway:activity" {
		return live(gw, nodes), nil
	}
	nodes = slices.DeleteFunc(nodes, func(n instance) bool { return !slices.Contains(q["endpoint"], n.ID) })
	switch name {
	case "usage:report":
		q.Del("archive")
		if archive {
			q.Set("archive", "1")
		}
		if len(q["metric"]) > 16 {
			return nil, errors.New("too many metrics")
		}
		for _, key := range q["metric"] {
			if !metricPath.MatchString(key) {
				return nil, errors.New("invalid metric")
			}
		}
		return s.historyView(ctx, nodes, q)
	case "usage:valuation":
		return valuation(ctx, nodes)
	case "archive:read":
		if archive {
			return s.requestContext(ctx, nodes, q)
		}
	case "archive:search":
		if archive {
			return s.find(ctx, nodes, searchQuery{Session: q.Get("session"), Query: q.Get("query")})
		}
	}
	return nil, errors.New("read denied")
}

type charge struct {
	Node    string  `json:"node"`
	Day     string  `json:"day"`
	Model   string  `json:"model"`
	USD     float64 `json:"usd"`
	Unknown bool    `json:"unknown"`
}

func valuation(ctx context.Context, nodes []instance) ([]*charge, error) {
	byProvider := map[string]instance{}
	for _, node := range nodes {
		for _, id := range node.Providers {
			byProvider[id] = node
		}
	}
	type key struct{ node, day, model string }
	totals := map[key]*charge{}
	out := []*charge{}
	if len(nodes) == 0 {
		return out, nil
	}
	defer provider.Hold()()
	cost := usage.APICoster()
	if f := usage.VisitWhole(time.Time{}, func(r usage.Record) {
		if ctx.Err() != nil || r.IsReported() || r.Computer != "" || r.TriedOnly() {
			return
		}
		n, ok := byProvider[r.Provider]
		if !ok || !n.owns(r.Provider, r.Host) {
			return
		}
		usd, known := cost(r)
		if !known && r.OwnCost != nil {
			usd, known = *r.OwnCost, true
		}
		if !known && r.Input+r.Output+r.CacheWrite+r.CacheRead == 0 {
			return
		}
		k := key{n.ID, r.Time.UTC().Format(time.DateOnly), r.Model}
		v := totals[k]
		if v == nil {
			v = &charge{Node: k.node, Day: k.day, Model: k.model}
			totals[k] = v
			out = append(out, v)
		}
		if known {
			v.USD += usd
		} else {
			v.Unknown = true
		}
	}); f != nil {
		return nil, f
	}
	return out, ctx.Err()
}
