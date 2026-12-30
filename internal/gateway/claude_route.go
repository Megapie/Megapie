package gateway

import (
	"net/http"
	"strings"

	"github.com/yetone/magpie/internal/claudecode"
	"github.com/yetone/magpie/internal/provider"
)

// claudeInheritPrompts open the system prompts of Claude Code's built-in
// subagents whose definitions say model "inherit": Explore and Plan.
// Claude Code reads a definition's model before CLAUDE_CODE_SUBAGENT_MODEL,
// so these two ran on the lead's model while general-purpose, which names
// none, followed the variable (#7176, Claude Code 2.1.327; on a provider
// other than Anthropic's own, Explore is pinned to "inherit" outright).
// A custom agent has a prompt of its own, and its model: line, whatever
// it names, stays Claude Code's to apply, as do the variable's other
// readers. Claude Code's CLAUDE_CODE_SUBAGENT_MODEL_FORCE would move
// those too, so it is not written.
var claudeInheritPrompts = []string{
	"You are a file search specialist for Claude Code",
	"You are a software architect and planning specialist for Claude Code",
}

func (clients *Agents) claudeSubagent(sub string, body []byte) (model, effort string) {
	if sub == "" || clients.ClaudeSubagent == nil || !claudeInherits(body) {
		return "", ""
	}
	return askedAt(clients.ClaudeSubagent("claude"))
}

func claudeInherits(body []byte) bool {
	found := false
	for _, p := range claudeInheritPrompts {
		if bodyHas(body, p) {
			found = true
			break
		}
	}
	if !found || !hasTools(body) {
		return false
	}
	sys := topGet(body, "system")
	texts := []string{sys.String()}
	if sys.IsArray() {
		texts = texts[:0]
		for _, b := range sys.Array() {
			texts = append(texts, b.Get("text").String())
		}
	}
	for _, t := range texts {
		for _, p := range claudeInheritPrompts {
			if strings.Contains(t, p) {
				return true
			}
		}
	}
	return false
}

const (
	movedClassifier = "classifier"  // Claude Code's auto mode classifier: the model /model moved its tier to
	movedClaudeTier = "claude-tier" // Claude Code's model set for a tier
)

func (clients *Agents) claudeTierStandIn(asked string) string {
	if clients.StandIn == nil {
		return ""
	}
	if gid, ok := provider.GroupFor(asked); ok && !strings.HasPrefix(gid, provider.GroupPrefix+"auto-") {
		return ""
	}
	m := clients.StandIn("claude", asked)
	if m == asked {
		return ""
	}
	return m
}

func (clients *Agents) claudeIntent(r *http.Request, named string, in agentInput) (out agentIntent) {
	out.model, out.why = clients.classifierStandIn(in.from, named, in.body), movedClassifier
	if out.model == "" && claudecode.RequestTier(named) != "" {
		out.model, out.why = clients.claudeTierStandIn(named), movedClaudeTier
	}
	out.subagent, out.effort = clients.claudeSubagent(subOf(r.Header), in.body)
	out.effortOnMove = true
	return out
}
