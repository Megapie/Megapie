package provider

import (
	"encoding/json"
	"strings"
	"sync"
)

// UsageAlias names a model's usage, after pricing, by a found group's public
// id, so both group spellings count together, including in old session
// files. Read once before any usage lock; the returned function reads no
// settings or providers. It is nil when no names need mapping.
func UsageAlias() func(string) string { return usageAliasFrom(usageGroupNames()) }

// UsageAliasKeyed is UsageAlias and the UsageNamesKey of the names it was
// made from, from one read of them.
func UsageAliasKeyed() (func(string) string, string) {
	groups := usageGroupNames()
	return usageAliasFrom(groups), usageNamesKey(groups)
}

func usageAliasFrom(groups map[string]string) func(string) string {
	if len(groups) == 0 {
		return nil
	}
	var memo sync.Map
	return func(model string) string {
		if v, ok := memo.Load(model); ok {
			return v.(string)
		}
		// a usage row's model can be lent over a decode buffer that is
		// reused for the next row; a memo key or value held past this call
		// must own its bytes, or a later row rewrites a hashed key (#10533)
		model = strings.Clone(model)
		out := publicRef(model, func(gid string) string { return groups[gid] })
		memo.Store(model, out)
		return out
	}
}

// usageGroupNames is the spelling of every found group that has a public id.
// A user's pre-existing provider named auto keeps ownership of auto/<model>.
// It holds the catalog: usage asks for it on every Sessions poll and summary
// key, and unheld each ask built every provider's entries and the found
// groups again (#5978).
func usageGroupNames() map[string]string {
	defer Hold()()
	var names map[string]string
	if autoRefsOn() {
		for _, g := range sharedGroups() {
			if g.Spelled != "" {
				if names == nil {
					names = map[string]string{}
				}
				names[g.ID] = g.Spelled
			}
		}
	}
	return names
}

// UsageNamesKey changes when a found group's public spelling does, so a
// cached view never holds the names from before a catalog change.
func UsageNamesKey() string { return usageNamesKey(usageGroupNames()) }

func usageNamesKey(groups map[string]string) string {
	b, _ := json.Marshal(groups)
	return string(b)
}
