package gateway

import (
	"github.com/yetone/magpie/internal/capre"
)

// An agent that loads its tools when it needs them (pi's and T3 Code's
// tool_search, Gearclickist on Discord) declares a few tools and
// tool_search in each request, while its history holds calls to tools a
// search found earlier and the request no longer declares; one that has
// no tools to offer sends "tools": [] beside a history of calls. OpenAI's
// Chat and Responses APIs and Gemini take such a history. Anthropic's
// Messages API takes a call to a tool it isn't given, but not a call with
// no tools at all ("Requests which include `tool_use` or `tool_result`
// blocks must define tools"), so anthropicBody declares a stub for each
// tool the history called when the request has none, with tool_choice
// none: the client offered nothing to call.

// stubToolDescription is a stub's description: the call it stands for
// was made earlier and the tool isn't offered now.
const stubToolDescription = "Called earlier in this conversation; not available now."

// anthropicToolName is a name Anthropic takes for a tool.
var anthropicToolName = capre.MustCompile(`^[a-zA-Z0-9_-]+$`, 128)

// eachObject calls f with each object in arr, valid JSON.
func eachObject(arr []byte, f func(obj []byte)) {
	eachElement(arr, func(el []byte) bool {
		if el[0] == '{' {
			f(el)
		}
		return true
	})
}

// historyCallNames is the names of the tools r's history calls that
// Anthropic takes as a tool's name, in order, each once.
func historyCallNames(r *Request) []string {
	var names []string
	seen := map[string]bool{}
	for _, m := range r.Messages {
		for _, p := range m.Parts {
			if p.Kind == ToolCall && !seen[p.Name] && anthropicToolName.MatchString(p.Name) {
				seen[p.Name] = true
				names = append(names, p.Name)
			}
		}
	}
	return names
}
