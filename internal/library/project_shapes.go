package library

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
)

// A project's claudePlugins read in the shape another build of magpie wrote
// it in too (#7282, jinpwng): a map of plugin id to on (true) or off. It
// used to fail the whole library's read, so nothing could be changed. It's
// read as magpie's own shape: a plugin on is in the list, one off is left
// out, as magpie turns on only and writes nothing for it. The file is
// untouched until magpie next writes it, and then the bytes it had are
// kept beside it first, as library.json.before-reshape (reshapedCopy).
//
// The Pi packages a project was given one by one are no longer kept: what
// an older magpie wrote for them in .pi/settings.json is the user's now
// (keepPluginPiRecs), never taken out.
func (p *Project) UnmarshalJSON(b []byte) error {
	type plain Project
	x := struct {
		*plain
		ClaudePlugins json.RawMessage `json:"claudePlugins,omitempty"`
	}{plain: (*plain)(p)}
	if err := json.Unmarshal(b, &x); err != nil {
		return err
	}
	on, other, err := readClaudePlugins(x.ClaudePlugins)
	if err != nil {
		return fmt.Errorf("project %s: claudePlugins: %w", p.Dir, err)
	}
	p.ClaudePlugins, p.reshaped = on, p.reshaped || other
	p.keepPluginPiRecs()
	return nil
}

func nullish(b json.RawMessage) bool { return len(b) == 0 || string(b) == "null" }

// readClaudePlugins: a list of ids, or a map of id to whether it's on
func readClaudePlugins(b json.RawMessage) (on []string, other bool, err error) {
	if nullish(b) {
		return nil, false, nil
	}
	if json.Unmarshal(b, &on) == nil {
		return on, false, nil
	}
	var m map[string]bool
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, false, fmt.Errorf("neither a list of plugin ids nor a map of id to on")
	}
	for id, yes := range m {
		if yes {
			on = append(on, id)
		}
	}
	sort.Strings(on)
	return on, true, nil
}

// reshapedCopy keeps the library file's bytes before the first write that
// would put a project read in another shape (Project.UnmarshalJSON) in
// magpie's own, unless a copy is there already. A copy that can't be made
// stops the write: the file stays as it was.
func (l *Library) hasReshaped() bool {
	// a worktree's record is read the same way as its project's
	return slices.ContainsFunc(l.Projects, func(p *Project) bool {
		return p.reshaped || slices.ContainsFunc(p.Trees, func(t *Project) bool { return t.reshaped })
	})
}

func (l *Library) reshapedCopy() error {
	if !l.hasReshaped() {
		return nil
	}
	to := l.file() + ".before-reshape"
	if _, err := os.Stat(to); err == nil {
		return nil
	}
	b, err := os.ReadFile(l.file())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.WriteFile(to, b, 0o600)
}
