package library

import (
	"os"
	"path/filepath"
	"strings"
)

var pluginEnvNames = []string{"CLAUDE_PLUGIN_ROOT", "CLAUDE_PLUGIN_DATA"}

// pluginSub replaces ${NAME} and $NAME with the plugin's folders.
func pluginSub(name string) func(string) string {
	root, data := pluginDir(name), pluginData(name)
	return strings.NewReplacer("${CLAUDE_PLUGIN_ROOT}", root, "$CLAUDE_PLUGIN_ROOT", root,
		"${CLAUDE_PLUGIN_DATA}", data, "$CLAUDE_PLUGIN_DATA", data).Replace
}

// pluginServerEnv gives a plugin's command server the variables Claude
// Code gives it, unless the plugin set them itself.
func pluginServerEnv(s *Server, name string) {
	if s.Transport != "stdio" && s.Transport != "" {
		return
	}
	for _, v := range pluginEnvNames {
		if _, ok := s.Env[v]; ok {
			continue
		}
		if s.Env == nil {
			s.Env = map[string]string{}
		}
		if v == "CLAUDE_PLUGIN_DATA" {
			s.Env[v] = pluginData(name)
		} else {
			s.Env[v] = pluginDir(name)
		}
	}
}

// pluginSkillText resolves ${NAME} in a skill's SKILL.md copied out of a
// plugin, as Claude Code does when it loads a plugin's skill.
func pluginSkillText(dir, name string) error {
	f := filepath.Join(dir, "SKILL.md")
	b, err := os.ReadFile(f)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	s := string(b)
	if !strings.Contains(s, "CLAUDE_PLUGIN_") {
		return nil
	}
	fi, err := os.Stat(f)
	if err != nil {
		return err
	}
	// one that came read-only can't be written over
	if err := os.Remove(f); err != nil {
		return err
	}
	return os.WriteFile(f, []byte(pluginSub(name)(s)), fi.Mode().Perm())
}

func (l *Library) healPluginRefs() {
	if len(l.Plugins) == 0 {
		return
	}
	ours := func(b string) bool { return b != "" && l.plugin(b) != nil }
	for _, s := range l.MCP {
		if s == nil || !ours(s.Bundle) {
			continue
		}
		reads := strings.Contains(s.Command, "CLAUDE_PLUGIN_")
		for _, a := range s.Args {
			reads = reads || strings.Contains(a, "CLAUDE_PLUGIN_")
		}
		for _, v := range s.Env {
			reads = reads || strings.Contains(v, "CLAUDE_PLUGIN_")
		}
		if reads {
			pluginServerEnv(s, s.Bundle)
		}
	}
}
