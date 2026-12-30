// Package library registers the Library and its independently switchable sections.
package library

import (
	"strings"

	lib "github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/library/sections"
	"github.com/yetone/magpie/internal/pluginrt"
)

type Settings struct {
	Disabled string `json:"disabled" title:"Disabled sections"`
}

func init() {
	pluginrt.Register(pluginrt.Manifest{
		ID: "library", API: "^1", Requires: []string{"window"},
		Name: "Library", Sub: "Instructions, MCP servers and skills",
		Parts:        []pluginrt.Part{{Slot: "nav.page", Key: "library"}},
		Settings:     Settings{},
		CleanConfig:  cleanConfig,
		FirstInstall: map[string]any{"disabled": "plugins"},
		Client: []string{
			"i18n.js", "library.css", "client.js", "entry.js",
			"instructions/client.js", "mcp/client.js", "mcp/keys.js", "skills/client.js", "plugins/client.js",
		},
		Changed: func(before, after pluginrt.Composed) error {
			old, next := sections.From(before), sections.From(after)
			if old == next || !old.Enabled && !next.Enabled {
				return nil
			}
			return lib.ApplySections(next)
		},
	})
}

func cleanConfig(config map[string]any) bool {
	disabled, ok := config["disabled"].(string)
	if !ok {
		return false
	}
	var keep []string
	for id := range strings.SplitSeq(disabled, ",") {
		id = strings.TrimSpace(id)
		if id != "" && !sections.Retired(id) {
			keep = append(keep, id)
		}
	}
	next := strings.Join(keep, ",")
	if next == disabled {
		return false
	}
	if next == "" {
		delete(config, "disabled")
	} else {
		config["disabled"] = next
	}
	return true
}
