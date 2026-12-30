// Package groups serves user-defined groups and routing strategies.
package groups

import (
	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
)

func init() {
	pluginrt.Register(pluginrt.Manifest{
		ID: "groups", API: "^1", Requires: []string{"window", "providers", "gateway"},
		Name: "Routing groups", Sub: "Group models and choose how providers and groups route requests",
		Opens: "groups",
		One:   "1 provider or group routed so", Many: "{n} providers and groups routed so",
		// a providers.json that can't be read is not known, so it stays on
		InUse: func() (int, error) {
			return provider.RoutingUses(func(name string) bool {
				_, ok := routes.Builtin[name]
				return ok
			})
		},
		Parts: []pluginrt.Part{{Slot: "part", Key: "groups"}},
		Apply: func(c *pluginrt.Ctx) error {
			for name, strategy := range routes.Builtin {
				c.OnDispose(routes.Register(name, strategy))
			}
			c.OnDispose(provider.ServeGroups())
			return nil
		},
	})
}
