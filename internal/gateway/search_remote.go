package gateway

import (
	"sync/atomic"

	"github.com/yetone/magpie/internal/provider"
)

const SearchingHeader = "X-Magpie-Searching"

// Web search as a Remote magpie's list says it.
const (
	searchNative = "native"
)

type remoteSearchKey struct {
	id, key, chat, responses, anthropic, gemini string
}

type remoteSearchIndex struct {
	byModel map[string]string
}

// remoteSearchKept caches each Remote magpie's per-model WebSearch capability
// per provider.StampNow (with singleflight), avoiding O(N²) p.Available()
// rebuilds across Searchers(), smallCandsOf(), and /v1/models (#10997).
var remoteSearchKept stamped[remoteSearchKey, remoteSearchIndex]

// remoteSearchBuilds counts how many times a Remote magpie's search index was
// built from p.Available(), for tests verifying O(1) rebuilds per stamp.
var remoteSearchBuilds atomic.Int64

func remoteSearchOf(p provider.Provider) remoteSearchIndex {
	k := remoteSearchKey{
		id:        p.ID,
		key:       p.Key,
		chat:      p.Chat,
		responses: p.Responses,
		anthropic: p.Anthropic,
		gemini:    p.Gemini,
	}
	return remoteSearchKept.get(k, func() remoteSearchIndex {
		remoteSearchBuilds.Add(1)
		avail := p.Available()
		idx := remoteSearchIndex{byModel: make(map[string]string)}
		for _, m := range avail {
			if m.WebSearch == "" {
				continue
			}
			if _, ok := idx.byModel[m.ID]; !ok {
				idx.byModel[m.ID] = m.WebSearch
			}
		}
		return idx
	})
}

// remoteSearch is how a Remote magpie says it searches the web for model,
// "" for another provider or a model it doesn't.
func remoteSearch(p provider.Provider, model string) string {
	if !p.IsRemoteMagpie() {
		return ""
	}
	return remoteSearchOf(p).byModel[model]
}

func webSearchOf(e provider.Entry) string {
	p := *e.Provider
	// one that acts only when asked (agy-cli) is never another magpie's
	// to pick by itself (searchRank)
	if e.Group == "" && !askedOnlySearcher(p) {
		if p.IsRemoteMagpie() && remoteSearch(p, e.Model) == searchNative || codeAssistSearches(p, provider.CodeAssist, e.Model) ||
			claudeAccount(p) || pluginSearches(p, e.Model) {
			return searchNative
		}
		for _, proto := range p.Speaks() {
			if proto == provider.Gemini && geminiKeySearches(p) {
				// googleSearch is Gemini's own (searchesFor): an image
				// model on the key searches for nothing
				if searchModel(e.Model) {
					return searchNative
				}
				continue
			}
			if proto == provider.Chat && chatPluginSearches(p) {
				// never another magpie's searcher for other models
				continue
			}
			if searchesItself(p, proto) || modelSearches(p, proto, e.Model) {
				return searchNative
			}
		}
	}
	return ""
}

// claudeAccount is a Claude subscription's sign-in, whose Claude Code runs
// a search offered to it with its own WebSearch (claudeCLIArgs): the
// searcher magpie picks first (searchRank).
func claudeAccount(p provider.Provider) bool {
	return p.Account != nil && p.Account.Agent == "claude"
}
