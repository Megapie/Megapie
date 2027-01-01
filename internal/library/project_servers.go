package library

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"

	"github.com/yetone/magpie/internal/claudelock"
	"github.com/yetone/magpie/internal/edit"
)

// Magpie gave a project MCP servers of its own and turned some of the
// Library's off in it. MegaPie does neither, and leaves a project as Magpie
// left it until it is one no longer: then what Magpie wrote for them comes
// out, by its own records of it.

// claudeLocal is what Magpie wrote in Claude Code's record of a project, the
// one at Root in ~/.claude.json's projects: Servers in its mcpServers and Off
// in its disabledMcpServers.
type claudeLocal struct {
	Root    string   `json:"root"`
	Servers []string `json:"servers,omitempty"`
	Off     []string `json:"off,omitempty"`
}

var codexProjectRel = projectMCPFiles["codex"].rel

// projectMCPFormat is the format of a project's file Magpie wrote servers in.
func projectMCPFormat(rel string) mcpFormat {
	switch rel {
	case "opencode.jsonc":
		return fmtOpenCode
	case "mcp.json": // CodeBuddy's, where there is no .mcp.json
		return fmtClaude
	}
	for _, f := range projectMCPFiles {
		if f.rel == rel {
			return f.format
		}
	}
	return fmtClaude
}

// syncProjectServers takes out what Magpie wrote for the project's servers
// once it is given none and has none turned off, as when it is removed.
func (l *Library) syncProjectServers(p *Project, b *backups, fail func(what string, err error)) {
	if len(p.Servers)+len(p.ServersOff) > 0 {
		return
	}
	// takeOut are the names still in the project's file once del took each
	// out of it, the file kept with the backups first
	takeOut := func(rel string, names []string, del func(abs, name string) error) (left []string) {
		abs := filepath.Join(p.Dir, filepath.FromSlash(rel))
		err := p.inside(abs)
		if err == nil {
			err = b.keep("project", abs)
		}
		for _, name := range names {
			if err == nil {
				err = del(abs, name)
			}
			if err != nil {
				fail("mcp:"+name, err)
				left = append(left, name)
			}
		}
		return left
	}
	p.CodexOff = takeOut(codexProjectRel, p.CodexOff, func(abs, name string) error {
		return edit.DelTOMLKey(abs, "mcp_servers."+name, "enabled")
	})
	for _, rel := range slices.Sorted(maps.Keys(p.Wrote)) {
		p.Wrote[rel] = takeOut(rel, p.Wrote[rel], func(abs, name string) error {
			return (&mcpFile{Path: abs, Format: projectMCPFormat(rel)}).del(name)
		})
		if len(p.Wrote[rel]) == 0 {
			delete(p.Wrote, rel)
		}
	}
	if err := p.clearClaudeLocal(b); err != nil {
		fail("mcp", err)
	}
}

// clearClaudeLocal takes what Magpie wrote out of Claude Code's record of
// the project.
func (p *Project) clearClaudeLocal(b *backups) error {
	if p.Claude == nil {
		return nil
	}
	path := claudeJSON()
	release, err := claudelock.Config(path)
	if err != nil {
		return err
	}
	defer release()
	if err := b.keep("claude", path); err != nil {
		return err
	}
	root, _ := jsonKey(p.Claude.Root)
	root = "projects." + root
	for _, name := range p.Claude.Servers {
		if err := edit.DelJSON(path, root+".mcpServers."+name); err != nil {
			return err
		}
	}
	if raw, ok := edit.GetJSONRaw(path, root+".disabledMcpServers"); ok {
		var off []string
		if err := json.Unmarshal([]byte(raw), &off); err != nil {
			return err
		}
		off = slices.DeleteFunc(off, func(n string) bool { return slices.Contains(p.Claude.Off, n) })
		if err := edit.SetJSON(path, edit.KV{Path: root + ".disabledMcpServers", Value: off}); err != nil {
			return err
		}
	}
	p.Claude = nil
	return nil
}
