// Package gateway shares the local gateway with authenticated callers.
package gateway

import (
	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/budget"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/gwbudget"
	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/settings"
)

// Settings are the page's settings, at their defaults.
type Settings struct {
	CallsPage int `json:"callsPage" title:"Recent calls at a time" description:"How many of the gateway's recent calls the page shows, and how many more each Show more adds" enum:"10,20,50,100"`
}

func init() {
	pluginrt.Register(pluginrt.Manifest{
		ID: "gateway", API: "^1", Requires: []string{"settings", "gateway"},
		Name: "Gateway sharing", Sub: "Allow other devices to use this gateway with a key. Manage access and limits per key.",
		One: "1 gateway key", Many: "{n} gateway keys",
		InUse: func() (int, error) {
			keys, err := access.List()
			return len(keys), err
		},
		Switch: &pluginrt.Switch{
			Enabled: func() bool {
				s := settings.Ref()
				return s.LAN || s.Tunnels
			},
			Set: func(on bool) error {
				return access.ConfigureLAN(on, false)
			},
		},
		Apply: func(c *pluginrt.Ctx) error {
			c.OnDispose(gwbudget.Limit(budget.Limiter{}))
			c.OnDispose(gateway.ServeSharing())
			return nil
		},
		Parts:    []pluginrt.Part{{Slot: "nav.page", Key: "gateway"}},
		Settings: Settings{CallsPage: 20},
		Client:   []string{"keys.js", "client.js", "settings.js"},
	})
}
