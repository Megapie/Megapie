package library

import (
	"slices"

	"github.com/yetone/magpie/internal/agent"
)

// PluginGap is a kind of a plugin's parts that an agent the plugin is given
// to gets none of, and why.
type PluginGap struct {
	Kind string `json:"kind"` // "skill", "MCP server", "hook", "subagent" or "command"
	Why  string `json:"why"`
}

// PluginTake is what one agent a plugin is given to takes of it.
type PluginTake struct {
	Agent string `json:"agent"`
	// Any is whether it takes a part of it at all
	Any bool `json:"any"`
	// Gaps are the kinds of parts it takes none of
	Gaps []PluginGap `json:"gaps,omitempty"`
}

// PluginTakes is what each agent b is given to takes of it. An agent chosen
// for a plugin isn't always given something: a hook under an event of
// Claude Code's own goes to no other agent, and pi has no hooks at all, so a
// plugin with that hook alone reached one agent of the four its line named
// (ylorn on Discord). It is nil while b is off.
func (v *View) PluginTakes(b PluginView) []PluginTake {
	if b.Plugin == nil || b.Off {
		return nil
	}
	out := []PluginTake{}
	for _, a := range b.Agents {
		t := PluginTake{Agent: a}
		if slices.Contains(b.Native, a) || a == "claude" && b.ClaudeNative != "" || b.whole && (nativeAgent(a) || agyTakes(a)) {
			t.Any = true // it has the plugin itself, whole
			out = append(out, t)
			continue
		}
		part := func(kind string, n int, takes bool, why string) {
			switch {
			case n == 0:
			case takes:
				t.Any = true
			default:
				t.Gaps = append(t.Gaps, PluginGap{Kind: kind, Why: why})
			}
		}
		var at *AgentView
		if i := slices.IndexFunc(v.Agents, func(x AgentView) bool { return x.ID == a }); i >= 0 {
			at = &v.Agents[i]
		}
		// one the page doesn't list just now is given its files when it
		// is back: nothing says it takes none
		part("skill", len(b.Skills), at == nil || at.Skills != "", "it has no place for skills")
		part("MCP server", len(b.MCP), at == nil || at.MCP != "", "it has no place for MCP servers")
		// a Pi package's extensions are Pi's, in a project given it
		t.Any = t.Any || len(b.Extensions) > 0 && a == "pi"
		out = append(out, t)
	}
	return out
}

// agentName is the name of the agent with that id, or the id.
func agentName(id string) string {
	if a, err := agent.Find(id); err == nil {
		return a.Name
	}
	return id
}
