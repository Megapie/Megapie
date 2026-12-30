package warmups

import (
	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/provider"
)

func init() {
	pluginrt.Register(pluginrt.Manifest{
		ID: "warmups", API: "^1", Requires: []string{"window", "settings"},
		Name: "Claude Warm-up", Sub: "Only when Claude reports an available 5-hour allowance",
		Opens: "providers",
		Apply: func(c *pluginrt.Ctx) error {
			provider.EnableClaudeWarmup(true)
			c.OnDispose(func() { provider.EnableClaudeWarmup(false) })
			return nil
		},
		Parts: []pluginrt.Part{{Slot: "part", Key: "warmups"}},
	})
}
