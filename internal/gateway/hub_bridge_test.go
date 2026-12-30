package gateway

import (
	"context"

	"slices"
)

// bridgeHub is fakeHub whose Tools, as the library's, leaves out a
// Remote magpie's router for a request of another magpie's router, and
// says which requests were.
type bridgeHub struct {
	*fakeHub
	fromRouter []bool
}

type bridgeView struct {
	HubView
	bridge *bridgeHub
}

func (b *bridgeHub) ForAgent(agent string) HubView {
	return bridgeView{b.fakeHub.ForAgent(agent), b}
}

func (v bridgeView) Tools(ctx context.Context, servers ...string) []HubTool {
	b := v.bridge
	b.mu.Lock()
	b.fromRouter = append(b.fromRouter, FromRouter(ctx))
	b.mu.Unlock()
	ts := v.HubView.Tools(ctx, servers...)
	if FromRouter(ctx) {
		ts = slices.DeleteFunc(slices.Clone(ts), func(t HubTool) bool { return t.Server == "home" })
	}
	return ts
}
