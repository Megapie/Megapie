package library

import (
	"errors"
	"fmt"
	"slices"
)

// projectPluginTakes says whether an agent takes any part of a plugin in
// a project.
func projectPluginTakes(id string) bool {
	return ProjectSkillsDir(id) != ""
}

// withPlugins are the project's skills with the
// parts of its plugins added, each for those of the plugin's agents that
// take it in a project: new maps, the project's own left as they are. A
// plugin turned off, or gone from the library, gives nothing; a part
// taken out of the library one by one, or one that is another's by now,
// isn't the plugin's.
func (l *Library) withPlugins(p *Project) map[string][]string {
	if len(p.Plugins) == 0 {
		return p.Skills
	}
	clone := func(m map[string][]string) map[string][]string {
		out := make(map[string][]string, len(m))
		for k, v := range m {
			out[k] = slices.Clone(v)
		}
		return out
	}
	skills := clone(p.Skills)
	add := func(m map[string][]string, name string, agents []string, takes func(string) bool) {
		for _, a := range agents {
			if takes(a) {
				m[name] = set(m[name], a, true)
			}
		}
	}
	natives := l.projectClaudeNatives(p)
	for name, agents := range p.Plugins {
		b := l.plugin(name)
		if b == nil || b.Off {
			continue
		}
		agents = withoutClaudeNative(agents, natives, name)
		for _, n := range b.Skills {
			if s := l.skill(n); s != nil && s.Bundle == b.Name {
				add(skills, n, agents, func(a string) bool { return ProjectSkillsDir(a) != "" })
			}
		}
	}
	return skills
}

// ProjectPlugin sets which agents get a library plugin in a project: each
// of its parts goes to those of them that take it there. None takes the
// plugin out of the project, and with it only what magpie wrote for it.
func ProjectPlugin(dir, name string, agents []string) (*Result, error) {
	for _, a := range agents {
		if err := checkAgent(a); err != nil {
			return nil, err
		}
	}
	return change(func(l *Library) error {
		p := l.project(dir)
		if p == nil {
			return fmt.Errorf("no project %s", dir)
		}
		if name == "" {
			return errors.New("no plugin given")
		}
		var ids []string
		for _, id := range agents {
			if !projectPluginTakes(id) {
				return fmt.Errorf("MegaPie knows of nowhere %s reads a project's skills from", id)
			}
			ids = set(ids, id, true)
		}
		if len(ids) == 0 {
			delete(p.Plugins, name)
			if len(p.Plugins) == 0 {
				p.Plugins = nil
			}
			return nil
		}
		plugin := l.plugin(name)
		if plugin == nil {
			return fmt.Errorf("no plugin called %s", name)
		}
		if len(plugin.MCP) > 0 && len(plugin.Skills)+len(plugin.Extensions) == 0 {
			return fmt.Errorf("plugin %s has no project components", name)
		}
		if p.Plugins == nil {
			p.Plugins = map[string][]string{}
		}
		p.Plugins[name] = ids
		return nil
	})
}

// dropProjectPlugin takes a plugin out of every project, and their
// worktrees: it is leaving the library.
func (l *Library) dropProjectPlugin(name string) {
	for _, p := range l.Projects {
		delete(p.Plugins, name)
		if len(p.Plugins) == 0 {
			p.Plugins = nil
		}
	}
}
