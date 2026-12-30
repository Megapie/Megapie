package gui

import (
	"encoding/json"
	"github.com/yetone/magpie/internal/agent"
	"net/http"
)

func claudeOptionsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/settings/claude-cache", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Knob, Value string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := agent.ClaudeCacheSet("", in.Knob, in.Value); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// Claude Code's commit trailer (Co-Authored-By) on or off
	// (agent.ClaudeAttributionSet; 9_bishi on X)
	mux.HandleFunc("POST /api/settings/claude-attribution", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := agent.ClaudeAttributionSet("", in.On); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
}

// claudeCacheJSON is one of Claude Code's prompt-cache lifetimes: its
// knob (agent.ClaudeCache, agent.ClaudeSubCache), the value it runs at ("" for
// Claude Code's own default), and the variable that sets it, when one does.
type claudeCacheJSON struct {
	Knob   string `json:"knob"`
	Value  string `json:"value,omitempty"`
	Locked string `json:"locked,omitempty"`
}

func claudeCacheState() []claudeCacheJSON {
	var out []claudeCacheJSON
	for _, knob := range []string{agent.ClaudeCache, agent.ClaudeSubCache} {
		s, err := agent.ClaudeCacheValue("", knob)
		if err != nil {
			continue
		}
		out = append(out, claudeCacheJSON{Knob: knob, Value: s.Value, Locked: s.Locked})
	}
	return out
}
