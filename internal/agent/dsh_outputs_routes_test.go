package agent

import (
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/filememo"
	"gopkg.in/yaml.v3"
)

// A maxTokens typed by hand into a model on any of magpie's dsh routes
// stays, not only on the last route written; and a sync that changes
// nothing writes no stash (each write drops every cache built on the
// files read). One record serves every route: written a route at a time,
// each write dropped the models of the routes before it.
func TestDshKeepsMaxTokensOnEveryRoute(t *testing.T) {
	syncHome(t)
	models := []catalog.Model{
		{ID: "relay/chat-model", Name: "Chat", Context: 1000000, Output: 16384},
		{ID: "relay/messages-model", Name: "Messages", Context: 1000000, Output: 16384, APIs: []string{"anthropic"}},
	}
	providers := &yaml.Node{Kind: yaml.MappingNode}
	put := func() {
		t.Helper()
		if err := dshPutProviders(providers, true, models, "http://127.0.0.1:1", dshNames{}); err != nil {
			t.Fatal(err)
		}
	}
	maxTokens := func(route, id string) *yaml.Node {
		t.Helper()
		ms := yamlKey(yamlKey(providers, route), "models")
		if ms == nil {
			t.Fatalf("no models on route %s", route)
		}
		for _, m := range ms.Content {
			if v := yamlKey(m, "id"); v != nil && v.Value == id {
				if mt := yamlKey(m, "maxTokens"); mt != nil {
					return mt
				}
			}
		}
		t.Fatalf("no maxTokens for %s on route %s", id, route)
		return nil
	}
	put()
	chat, msgs := dshRoute, dshRoute+"-anthropic"
	wantChat, wantMsgs := maxTokens(chat, "relay/chat-model").Value, maxTokens(msgs, "relay/messages-model").Value

	gen := filememo.Gen()
	put()
	if filememo.Gen() != gen {
		t.Error("a sync that changed nothing wrote the stash")
	}

	// typed by hand on each route: both stay
	maxTokens(chat, "relay/chat-model").Value = "1234"
	maxTokens(msgs, "relay/messages-model").Value = "5678"
	put()
	if got := maxTokens(chat, "relay/chat-model").Value; got != "1234" {
		t.Errorf("maxTokens typed on the Chat route = %s after a sync, want 1234 kept (MegaPie's %s)", got, wantChat)
	}
	if got := maxTokens(msgs, "relay/messages-model").Value; got != "5678" {
		t.Errorf("maxTokens typed on the Messages route = %s after a sync, want 5678 kept (MegaPie's %s)", got, wantMsgs)
	}
}

// A model magpie lists with no maxTokens (dshRouteMaxTokens) loses the one
// magpie wrote for it before, on every route, so dsh stops reserving it;
// one the user typed stays, as does a defaultMaxTokens set on the route.
func TestDshDropsItsOwnMaxTokensOnly(t *testing.T) {
	syncHome(t)
	models := []catalog.Model{
		{ID: "relay/chat-model", Name: "Chat", Context: 200000, Output: 100000},
		{ID: "relay/typed-model", Name: "Typed", Context: 200000, Output: 100000},
		{ID: "relay/messages-model", Name: "Messages", Context: 256000, Output: 128000, APIs: []string{"anthropic"}},
	}
	// what magpie wanted for them before, the half-a-window rule's
	outputsKept("dsh:routes", map[string]int{"relay/chat-model": 50000, "relay/typed-model": 50000, "relay/messages-model": 64000}, nil)
	chat, msgs := dshRoute, dshRoute+"-anthropic"
	providers := &yaml.Node{Kind: yaml.MappingNode}
	put := func() {
		t.Helper()
		if err := dshPutProviders(providers, true, models, "http://127.0.0.1:1", dshNames{}); err != nil {
			t.Fatal(err)
		}
	}
	model := func(route, id string) *yaml.Node {
		t.Helper()
		for _, m := range yamlKey(yamlKey(providers, route), "models").Content {
			if v := yamlKey(m, "id"); v != nil && v.Value == id {
				return m
			}
		}
		t.Fatalf("no %s on route %s", id, route)
		return nil
	}
	put()
	// the file as magpie wrote it before, with one typed by hand and a
	// route default the user set
	yamlSetKey(model(chat, "relay/chat-model"), "maxTokens", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "50000"})
	yamlSetKey(model(chat, "relay/typed-model"), "maxTokens", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "20000"})
	yamlSetKey(model(msgs, "relay/messages-model"), "maxTokens", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "64000"})
	yamlSetKey(yamlKey(providers, msgs), "defaultMaxTokens", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "8192"})
	put()
	for _, c := range []struct{ route, id, want string }{
		{chat, "relay/chat-model", ""},
		{chat, "relay/typed-model", "20000"},
		{msgs, "relay/messages-model", ""},
	} {
		got := ""
		if v := yamlKey(model(c.route, c.id), "maxTokens"); v != nil {
			got = v.Value
		}
		if got != c.want {
			t.Errorf("%s on %s: maxTokens %q after a sync, want %q", c.id, c.route, got, c.want)
		}
	}
	// a limit typed on a model magpie lists without one, after magpie has
	// written the file that way, is the user's too
	yamlSetKey(model(chat, "relay/chat-model"), "maxTokens", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "16000"})
	put()
	if v := yamlKey(model(chat, "relay/chat-model"), "maxTokens"); v == nil || v.Value != "16000" {
		t.Errorf("relay/chat-model: maxTokens %v typed after MegaPie listed none, want 16000 kept", v)
	}
	for route, want := range map[string]string{chat: "100000", msgs: "8192"} {
		if v := yamlKey(yamlKey(providers, route), "defaultMaxTokens"); v == nil || v.Value != want {
			t.Errorf("route %s: defaultMaxTokens %v, want %s", route, v, want)
		}
	}
}

// Upgrading from the fixed defaultMaxTokens: 32768 magpie previously wrote
// raises each route to its largest omitted model (#9522, #10288), tracks later
// route changes in both directions, and keeps a non-32768 value the user typed
// either before or after upgrade.
func TestDshUpgradesOwnDefaultMaxTokensOnly(t *testing.T) {
	syncHome(t)
	gw := "http://127.0.0.1:1"
	providers := &yaml.Node{Kind: yaml.MappingNode}
	put := func(models []catalog.Model) {
		t.Helper()
		if err := dshPutProviders(providers, true, models, gw, dshNames{}); err != nil {
			t.Fatal(err)
		}
	}
	defOf := func(route string) string {
		t.Helper()
		if v := yamlKey(yamlKey(providers, route), "defaultMaxTokens"); v != nil {
			return v.Value
		}
		return ""
	}
	base := []catalog.Model{
		{ID: "ollama/flash", Name: "Flash", Context: 1000000, Output: 384000},
		{ID: "google/gemini", Name: "Gemini", Context: 1048576, Output: 65536},
		{ID: "anth/opus", Name: "Opus", Context: 1000000, Output: 128000, APIs: []string{"anthropic"}},
	}
	// Seed pre-upgrade routes with no "dsh:defaults" stash entry yet: magpie's
	// old 32768 on chat, and a user-typed 8192 on anthropic.
	seedRoute := func(key, api, val string) {
		n := &yaml.Node{Kind: yaml.MappingNode}
		yamlSetKey(n, "api", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: api})
		yamlSetKey(n, "baseURL", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: gw + "/v1"})
		yamlSetKey(n, "apiKeyEnv", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: dshKeyRef})
		yamlSetKey(n, "defaultMaxTokens", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: val})
		yamlSetKey(providers, key, n)
	}
	seedRoute(dshRoute, "openai-completions", "32768")
	seedRoute(dshRoute+"-anthropic", "anthropic-messages", "8192")
	put(base)
	if got := defOf(dshRoute); got != "384000" {
		t.Fatalf("chat pre-upgrade 32768 -> %q, want 384000", got)
	}
	if got := defOf(dshRoute + "-anthropic"); got != "8192" {
		t.Fatalf("anthropic pre-upgrade user 8192 -> %q, want 8192 kept", got)
	}
	// A larger omitted model raises magpie's value; dropping back lowers it.
	put(append(base, catalog.Model{ID: "wb/flash", Name: "WB", Context: 1000000, Output: 393216}))
	if got := defOf(dshRoute); got != "393216" {
		t.Fatalf("chat with 393216 model -> %q, want 393216", got)
	}
	put([]catalog.Model{base[1]})
	if got := defOf(dshRoute); got != "65536" {
		t.Fatalf("chat after dropping larger models -> %q, want 65536", got)
	}
	// A hand edit after sync stays on later syncs.
	yamlSetKey(yamlKey(providers, dshRoute), "defaultMaxTokens", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "24576"})
	put(base)
	if got := defOf(dshRoute); got != "24576" {
		t.Fatalf("chat after user edit -> %q, want 24576 kept", got)
	}
}
