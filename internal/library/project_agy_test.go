package library

import (
	"path/filepath"
	"testing"
)

// PStack at 36b090e3aa896543a4855da461c4fb48becc0caa (#7507), byte for
// byte: Claude Code's hooks/hooks.json, Antigravity's own hooks.json at
// the plugin's root, its .antigravity-plugin manifest, and a subagent.
const (
	pstackClaudeHooks = `{
  "hooks": {
    "SessionStart": [
      {
        "matcher": "startup|resume|clear|compact",
        "hooks": [
          {
            "type": "command",
            "command": "\"${CLAUDE_PLUGIN_ROOT}/hooks/session-start.sh\" claude",
            "statusMessage": "Loading pstack routing"
          }
        ]
      }
    ]
  }
}
`
	pstackAgyHooks = `{
  "pstack-routing": {
    "SessionStart": [
      {
        "type": "command",
        "command": "./hooks/session-start.sh agy"
      }
    ]
  }
}
`
	pstackAgyManifest = `{
  "name": "pstack",
  "version": "0.9.151",
  "description": "If you want to go fast, go deep first. pstack helps you write less, but higher quality code. rigorous agent workflows you can parallelize with confidence. Ported from cursor/plugins/pstack to Antigravity. Original pstack by Lauren Tan (poteto).",
  "author": "Michael Denyer",
  "logo": "assets/pstack-icon.png",
  "repository": "https://github.com/michael-denyer/pstack-claude"
}
`
	pstackAgent = "---\nname: poteto-agent\ndescription: Delegate subagent for code-writing and helper tasks spawned during a `/poteto-mode` run. Use for delegates, not as the runner for `/poteto-mode` itself.\n---\n\n# Poteto subagent\n\nYou are operating as poteto-mode's full agent style.\n"
)

// agyProject is a sandbox with PStack in the library, given to no agent
// (agents=none), and a project.
func agyProject(t *testing.T) (root, a string) {
	t.Helper()
	h := sandbox(t)
	pluginAgents(t, h)
	src := filepath.Join(t.TempDir(), "pstack")
	write(t, filepath.Join(src, ".antigravity-plugin/plugin.json"), pstackAgyManifest)
	write(t, filepath.Join(src, "hooks/hooks.json"), pstackClaudeHooks)
	write(t, filepath.Join(src, "hooks.json"), pstackAgyHooks)
	write(t, filepath.Join(src, "hooks/session-start.sh"), "#!/bin/sh\necho '{}'\n")
	write(t, filepath.Join(src, "agents/poteto-agent.md"), pstackAgent)
	ok(t)(InstallPlugins(src, nil, []string{}))
	a = filepath.Join(t.TempDir(), "a")
	gitInit(t, a)
	ok(t)(AddProject(a))
	return filepath.Join(Dir(), "plugins", "pstack"), a
}
