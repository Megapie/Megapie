package library

import (
	"bytes"
	"encoding/json"
	"os"

	"github.com/tidwall/jsonc"

	"github.com/yetone/magpie/internal/edit"
)

// projectMCPFiles is the file, in a project, each agent reads the project's
// own MCP servers from — only those whose docs say so: Claude Code's
// .mcp.json (its project scope), Codex's .codex/config.toml (read in a
// trusted project only), Gemini CLI's .gemini/settings.json (its workspace
// settings), Cursor's .cursor/mcp.json, OpenCode's opencode.json at the
// project's root, ZCode's .zcode/config.json (its workspace scope:
// mcp.servers, as its user-wide cli/config.json has them; zcode.z.ai/en/docs/
// mcp-services, "Configuration Files and Default Load Paths") and Pi's
// .pi/mcp.json (mcpServers, read once the project is trusted; pi.dev/docs/
// latest/mcp, "Configure servers" — Pi's own MCP, 0.99 on, whatever
// extension the user's file is written for). Qoder's CLI (and Qoder CN's)
// reads .qoder/settings.json's mcpServers as its project level, beside
// .mcp.json (docs.qoder.com/cli/mcp-reference; @qoder-ai/qodercli and
// @qodercn-ai/qoderclicn 1.1.69 name the project folder .qoder alike).
// CodeBuddy Code reads the first there is of .mcp.json and mcp.json at the
// project's root (getMcpCandidatePaths for the project scope,
// @tencent-ai/codebuddy-code 2.164.0), and Droid .factory/mcp.json
// (docs.factory.com/cli/configuration/mcp). Qoder and CodeBuddy, like
// Claude Code, ask the user to approve a project's server before using
// it. TRAE CN reads .trae/mcp.json once its Enable Project MCP setting is
// on (its workbench, 2.3.105403). Qwen Code reads .qwen/settings.json's
// mcpServers as its workspace settings, in the shape of its user-wide
// file (loadSettings in packages/cli/src/config/settings.ts, QwenLM/
// qwen-code 0011d3aa). Antigravity — the app and agy alike —
// reads .agents/mcp_config.json, its workspace customization root's
// mcp_config.json, in the shape of its user-wide ~/.gemini/config one
// (agy 1.5.15's embedded docs: "Customization Roots" lists ".agents"
// relative to the workspace root, and "MCP Servers (mcp_config.json)"
// among what any root holds; agy 1.5.15 started a server from it, at the
// project's root and from a folder inside it, jiangnan_ on X).
// oh-my-pi reads .omp/mcp.json's mcpServers under every profile, regardless
// of PI_CONFIG_DIR (loadMCPServers in discovery/builtin.ts and docs/mcp-config.md,
// can1357/oh-my-pi e045d0a1).
// Each is written in the shape the agent's user-wide file has.
// DeepSeek Harness has none: its servers are @deepseek-ai/dsh-mcp-client
// rows in a profile's patch layers (bundles, the profile's and
// $DSH_HOME's cordis.patch.yml, --patch overlays; composeProfile in
// @deepseek-ai/dsh 0.2.1-rc.5's profile-boot), none of them the project's.
var projectMCPFiles = map[string]struct {
	rel    string
	format mcpFormat
}{
	"claude":    {".mcp.json", fmtClaude},
	"codex":     {".codex/config.toml", fmtCodex},
	"gemini":    {".gemini/settings.json", fmtGemini},
	"cursor":    {".cursor/mcp.json", fmtCursor},
	"opencode":  {"opencode.json", fmtOpenCode},
	"zcode":     {".zcode/config.json", fmtZCode},
	"pi":        {".pi/mcp.json", fmtPiNative},
	"omp":       {".omp/mcp.json", fmtOmp},
	"qoder":     {".qoder/settings.json", fmtOmp},
	"qoder-cn":  {".qoder/settings.json", fmtOmp},
	"codebuddy": {".mcp.json", fmtClaude},
	"droid":     {".factory/mcp.json", fmtClaude},
	"trae-cn":   {".trae/mcp.json", fmtTrae},
	"qwen":      {".qwen/settings.json", fmtQwen},
	// one file for both, as their user-wide one is
	"agy":         {".agents/mcp_config.json", fmtAntigravity},
	"antigravity": {".agents/mcp_config.json", fmtAntigravity},
	// a stdio server there starts once the user trusts it in Juggler
	// (loadMergedConfig and trust.go in cmd/juggler/mcp, v0.8.5)
	"juggler": {".juggler/mcp.json", fmtJuggler},
}

// ProjectMCPFile is the file, in a project, an agent reads the project's
// MCP servers from: "" for one magpie can't give a project's servers to.
func ProjectMCPFile(agent string) string { return projectMCPFiles[agent].rel }

// blankFile says whether a config file holds nothing but empty objects.
func blankFile(path string, format mcpFormat) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return os.IsNotExist(err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return true
	}
	var doc map[string]any
	if format == fmtCodex {
		err = edit.UnmarshalTOML(raw, &doc)
	} else {
		err = json.Unmarshal(jsonc.ToJSON(raw), &doc)
	}
	return err == nil && blankMap(doc)
}

func blankMap(m map[string]any) bool {
	for _, v := range m {
		sub, ok := v.(map[string]any)
		if !ok || !blankMap(sub) {
			return false
		}
	}
	return true
}
