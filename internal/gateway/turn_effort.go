package gateway

import (
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// Built once for the turn. Retries can have different model levels
// without changing the agent's pick.
type turnEfforts struct {
	group                    *provider.Group
	agent, agentPick, suffix string
}

type effortChoice struct {
	fixed string
}

func (t *turnEfforts) apply(c *candidate, proto provider.Protocol, body []byte) ([]byte, effortChoice) {
	var bound []string
	if t.group != nil {
		bound = t.group.Levels
	}
	var choice effortChoice
	var own []string
	var read bool
	levels := func() []string {
		if !read {
			own, read = c.p.Efforts(c.model), true
		}
		return own
	}
	choice.fixed = c.effort
	forced := choice.fixed
	if forced == "" {
		choice.fixed = withinLevels(t.suffix, bound)
		if choice.fixed == "" && t.agentPick != "" && !agyLevelAsked(t.agent, proto, body) && c.p.Thinks(c.model) {
			choice.fixed = withinLevels(t.agentPick, bound)
		}
		forced = choice.fixed
	}
	switch {
	case forced != "":
		forced = fitLevel(forced, levels())
		body = withModelEffort(proto, body, c.model, forced, levels())
	case len(bound) > 0:
		if e := agentEffort(proto, body); e != "" && e != "none" {
			if want := withinLevels(e, bound); want != e {
				body = withEffort(proto, body, want)
			}
		}
	}
	if t.group != nil && proto == provider.Responses {
		body = persistentFor(proto, body, levels(), bound)
	}
	return body, choice
}

// agyLevelAsked is whether Antigravity CLI's own request names a thinking
// level: its /effort on a Google model it knows, or --effort at launch.
// That is the user's pick of the moment and beats the row's, which stands
// for the sessions that send only thinkingBudget -1.
func agyLevelAsked(agent string, proto provider.Protocol, body []byte) bool {
	if agent != "agy" || proto != provider.Gemini {
		return false
	}
	var v struct {
		GC *struct {
			TC *struct {
				Level string `json:"thinkingLevel"`
			} `json:"thinkingConfig"`
		} `json:"generationConfig"`
		GC2 *struct {
			TC *struct {
				Level string `json:"thinking_level"`
			} `json:"thinking_config"`
		} `json:"generation_config"`
	}
	if decodeJSON(body, &v) != nil {
		return false
	}
	if v.GC != nil && v.GC.TC != nil && strings.TrimSpace(v.GC.TC.Level) != "" {
		return true
	}
	return v.GC2 != nil && v.GC2.TC != nil && strings.TrimSpace(v.GC2.TC.Level) != ""
}

// withinLevels is want, when levels offer it, else the level of levels
// nearest it (fitEffort). Codex's ultra is max with agents of its own, so
// a group that offers max offers it too.
func withinLevels(want string, levels []string) string {
	if want == "" || len(levels) == 0 || slices.Contains(levels, want) || want == "ultra" && slices.Contains(levels, "max") {
		return want
	}
	return fitEffort(want, levels)
}

// persistentFor is body with Codex's Persistent mode, which Codex sends as
// reasoning effort "disabled" (provider.PersistentEffort), asked of a
// member whose levels don't list it at its top level instead. A group
// offers the mode where a member has it (a ChatGPT account's
// gpt-6.3-astra), and a member of the same model elsewhere (Copilot's, a
// relay's) would be sent an effort no API of theirs takes. A member whose
// levels aren't known is asked high, as one is for any level
// (fitLevel). Any other effort goes as it is.
//
// bound are the levels the group offers the member where the user named
// them (groupLevels): Persistent is none of them, so every member, one
// that has it too, is sent the strongest of them at the level its model
// has nearest (zyh6036 on X: a group named low to high sent Codex's
// Persistent at max). The bound before it (withinLevels) doesn't see
// "disabled", the Responses word, as a level.
func persistentFor(proto provider.Protocol, body []byte, levels, bound []string) []byte {
	if proto != provider.Responses || len(bound) == 0 && slices.Contains(levels, provider.PersistentEffort) {
		return body
	}
	if e := agentEffort(proto, body); e != "disabled" && e != provider.PersistentEffort {
		return body
	}
	top := "high"
	own := slices.DeleteFunc(slices.Clone(levels), func(l string) bool { return l == "ultra" || l == provider.PersistentEffort })
	if len(own) > 0 {
		top = fitEffort("max", own)
	}
	if len(bound) > 0 {
		top = fitLevel(fitEffort(provider.PersistentEffort, bound), own)
	}
	return withEffort(proto, body, top)
}

// agentEffort is the reasoning level a request asks for in its own API's
// words: Chat's and Responses' as the agent named it (minimal and none
// kept), Anthropic's as requestEffort reads it. "" when it names none.
func agentEffort(proto provider.Protocol, body []byte) string {
	if proto == provider.Anthropic {
		return requestEffort(proto, body)
	}
	return strings.ToLower(strings.TrimSpace(bodyEffort(proto, body)))
}
