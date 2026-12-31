package provider

import (
	"testing"
)

// ownEntries: Codex's ChatGPT account, Devin's plugin and a relay all
// serve gpt-6-astra (freefcw on X), the relay first in the order; only the
// relay and Devin serve glm-6.
func ownEntries() []Entry {
	codex := Provider{ID: "codex", Account: &Account{Agent: "codex", User: "a@example.com"}}
	devin := Provider{ID: "devin-plugin", Account: &Account{Agent: "plugin"}}
	relay := Provider{ID: "relay"}
	e := func(p Provider, m string) Entry { return Entry{ID: p.ID + "/" + m, Model: m, Provider: &p} }
	return []Entry{
		e(relay, "gpt-6-astra"), e(relay, "glm-6"),
		e(devin, "gpt-6-astra"), e(devin, "glm-6"),
		e(codex, "gpt-6-astra"),
	}
}

// A bare name the asking agent's own subscription serves goes there,
// whether found groups are on, off or none, and says the one it went past
// when that is on; a group the user made by that name, a provider's id, a
// group's ref and another agent's request don't.
func TestOwnRoute(t *testing.T) {
	entries := ownEntries()
	off := autoGroups(entries, nil)
	on := cloneGroups(off)
	for i := range on {
		on[i].Disabled = false
	}
	for _, c := range []struct {
		name      string
		groups    []Group
		agent, id string
		to, group string
	}{
		{"on", on, "codex", "gpt-6-astra", "codex/gpt-6-astra", "group/auto-gpt-6-astra"},
		{"off", off, "codex", "gpt-6-astra", "codex/gpt-6-astra", ""},
		{"none", nil, "codex", "gpt-6-astra", "codex/gpt-6-astra", ""},
		{"1m mark", on, "codex", "gpt-6-astra[1m]", "codex/gpt-6-astra", "group/auto-gpt-6-astra"},
		{"another agent", on, "claude", "gpt-6-astra", "", ""},
		{"no agent", on, "", "gpt-6-astra", "", ""},
		{"a plugin", on, "plugin", "gpt-6-astra", "", ""},
		{"not its own", on, "codex", "glm-6", "", ""},
		{"provider named", on, "codex", "relay/gpt-6-astra", "", ""},
		{"group ref", on, "codex", "group/auto-gpt-6-astra", "", ""},
		{"auto ref", on, "codex", "auto/gpt-6-astra", "", ""},
		{"the user's group", []Group{{ID: "gpt-6-astra", Name: "Mine", Members: []string{"relay/gpt-6-astra"}}}, "codex", "gpt-6-astra", "", ""},
	} {
		to, group, ok := ownRouteIn(entries, c.groups, c.agent, c.id)
		if to != c.to || group != c.group || ok != (c.to != "") {
			t.Errorf("%s: %q %q %v, want %q %q", c.name, to, group, ok, c.to, c.group)
		}
	}
	// spelt otherwise by the vendor (sameModel), still its own
	dotted := []Entry{{ID: "codex/gpt-6.1-sol", Model: "gpt-6.1-sol", Provider: &Provider{ID: "codex", Account: &Account{Agent: "codex"}}}}
	if to, _, ok := ownRouteIn(dotted, nil, "codex", "gpt-6-1-sol"); !ok || to != "codex/gpt-6.1-sol" {
		t.Errorf("by its vendor's spelling: %q %v", to, ok)
	}
}

// #10147 (JJasonSun): the bare id of a model the agent's own subscription
// serves is that subscription's, whatever found group shares its name; a
// ref, a provider's id, another agent's or a model only others serve isn't.
func TestOwnServes(t *testing.T) {
	entries := ownEntries()
	for _, c := range []struct {
		agent, id string
		want      bool
	}{
		{"codex", "gpt-6-astra", true},
		{"codex", "gpt-6-astra[1m]", true},
		{"codex", "glm-6", false},
		{"codex", "codex/gpt-6-astra", false},
		{"codex", "auto/gpt-6-astra", false},
		{"codex", "group/auto-gpt-6-astra", false},
		{"claude", "gpt-6-astra", false},
		{"plugin", "gpt-6-astra", false},
		{"", "gpt-6-astra", false},
	} {
		if got := ownServesIn(entries, c.agent, c.id); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.agent, c.id, got, c.want)
		}
	}
}
