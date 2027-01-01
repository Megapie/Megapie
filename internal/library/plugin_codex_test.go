package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A plugin with only Codex's manifest (#7255) is imported like a Claude Code
// one: its skills and servers by the manifest's paths, and the hooks it names
// are Codex's own, given to Codex alone, as written.
func TestPluginCodexManifest(t *testing.T) {
	h := sandbox(t)
	pluginAgents(t, h)
	src := filepath.Join(t.TempDir(), "cx")
	write(t, filepath.Join(src, ".codex-plugin/plugin.json"), `{"name":"cx-kit","version":"0.3.0","description":"For Codex","skills":"./skills/","mcpServers":"./.mcp.json","hooks":"./codex-hooks.json"}`)
	write(t, filepath.Join(src, "skills/tdd/SKILL.md"), "---\nname: tdd\ndescription: Test first\n---\nWrite the test first.\n")
	write(t, filepath.Join(src, ".mcp.json"), `{"mcpServers":{"cx-db":{"command":"db"}}}`)
	write(t, filepath.Join(src, "codex-hooks.json"), `{"hooks":{
	  "PermissionRequest":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo ask"}]}],
	  "Stop":[{"hooks":[{"type":"command","command":"echo done"}]}],
	  "Nonsense":[{"hooks":[{"type":"command","command":"echo no"}]}]}}`)

	p, err := ProbePlugins(src)
	if err != nil || len(p.Candidates) != 1 {
		t.Fatalf("probe: %v %+v", err, p)
	}
	c := p.Candidates[0]
	if c.Name != "cx-kit" || c.Skills != 1 || c.MCP != 1 || !slices.Equal(whats(c.Left), []string{"hooks"}) {
		t.Fatalf("candidate: %+v", c)
	}
	ok(t)(InstallPlugins(src, nil, []string{"claude", "codex"}))
	gone(t, filepath.Join(h, ".codex/hooks.json"))
	there(t, filepath.Join(h, ".codex/skills/tdd"))
	if s := read(t, filepath.Join(h, ".claude/settings.json")); strings.Contains(s, "echo ask") || strings.Contains(s, "echo done") {
		t.Errorf("claude was given Codex's hooks:\n%s", s)
	}
	if !strings.Contains(read(t, filepath.Join(h, ".codex/config.toml")), "cx-db") {
		t.Errorf("codex lacks the server")
	}
	ok(t)(RemovePlugin("cx-kit"))
	gone(t, filepath.Join(h, ".codex/skills/tdd"))
}

// nowledgeCodex is Nowledge Mem's Codex plugin as its repository has it
// (nowledge-co/community 0da5326, nowledge-mem-codex-plugin): its manifest,
// .mcp.json and hooks/hooks.json as they are, and a stand-in for the
// script its context hooks run, which prints the plugin's two folders
// from the environment Codex gives a plugin's hook.
func nowledgeCodex(t *testing.T) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "nowledge-mem-codex-plugin")
	for _, f := range []string{".codex-plugin/plugin.json", ".mcp.json", "hooks/hooks.json"} {
		b, err := os.ReadFile(filepath.Join("testdata", "nowledge-codex", filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(src, filepath.FromSlash(f)), string(b))
	}
	write(t, filepath.Join(src, "hooks/nmem-context.py"), "import os\nprint(os.environ['PLUGIN_ROOT'] + '|' + os.environ['PLUGIN_DATA'])\n")
	write(t, filepath.Join(src, "skills/read-working-memory/SKILL.md"), "---\nname: read-working-memory\ndescription: Read it\n---\nRead it.\n")
	return src
}

// Nowledge Mem's Codex plugin (@x_czyt on X) works in Codex as the
// library gives it: each of its 8 hooks once, as Codex's own, run with
// the PLUGIN_ROOT and PLUGIN_DATA Codex sets for a plugin's hook, and
// its server with the APP header that tells Nowledge Mem it is Codex.
func TestPluginCodexNowledgeMem(t *testing.T) {
	defer func(o string) { cmdOS = o }(cmdOS)
	cmdOS = "linux"
	h := sandbox(t)
	pluginAgents(t, h)
	src := nowledgeCodex(t)

	p, err := ProbePlugins(src)
	if err != nil || len(p.Candidates) != 1 {
		t.Fatalf("probe: %v %+v", err, p)
	}
	if c := p.Candidates[0]; c.Name != "nowledge-mem" || c.MCP != 1 || !slices.Equal(whats(c.Left), []string{"hooks"}) {
		t.Fatalf("candidate: %+v", c)
	}
	ok(t)(InstallPlugins(src, nil, []string{"claude", "codex"}))

	gone(t, filepath.Join(h, ".codex/hooks.json"))
	if s := read(t, filepath.Join(h, ".claude/settings.json")); strings.Contains(s, "nmem") {
		t.Errorf("claude was given Codex's hooks:\n%s", s)
	}
	cfg := read(t, filepath.Join(h, ".codex/config.toml"))
	if !strings.Contains(cfg, "127.0.0.1:14242/mcp") || !strings.Contains(cfg, `APP = "Codex"`) {
		t.Errorf("codex's server lacks its url or APP header:\n%s", cfg)
	}

}

// Nowledge Mem's Codex docs name its repository (codex plugin marketplace
// add nowledge-co/community), whose Claude Code marketplace lists its
// Claude Code plugin by the same name: Codex's marketplace is read too,
// and its plugin offered beside it.
func TestPluginCodexMarketplace(t *testing.T) {
	h := sandbox(t)
	pluginAgents(t, h)
	repo := t.TempDir()
	write(t, filepath.Join(repo, ".claude-plugin/marketplace.json"), `{"name":"nowledge-community","plugins":[{"name":"nowledge-mem","source":"./nowledge-mem-claude-code-plugin"}]}`)
	write(t, filepath.Join(repo, "nowledge-mem-claude-code-plugin/.claude-plugin/plugin.json"), `{"name":"nowledge-mem"}`)
	write(t, filepath.Join(repo, "nowledge-mem-claude-code-plugin/skills/x/SKILL.md"), "---\nname: x\ndescription: x\n---\nx\n")
	write(t, filepath.Join(repo, ".agents/plugins/marketplace.json"), `{"name":"nowledge-community","interface":{"displayName":"Nowledge Community"},"plugins":[
	  {"name":"nowledge-mem","source":{"source":"local","path":"./nowledge-mem-codex-plugin"},"policy":{"installation":"AVAILABLE","authentication":"ON_INSTALL"},"category":"Productivity"},
	  {"name":"hidden","source":{"source":"local","path":"./hidden"},"policy":{"installation":"NOT_AVAILABLE"}}]}`)
	cx := nowledgeCodex(t)
	if err := os.Rename(cx, filepath.Join(repo, "nowledge-mem-codex-plugin")); err != nil {
		t.Fatal(err)
	}

	p, err := ProbePlugins(repo)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range p.Candidates {
		names = append(names, c.Name)
	}
	if strings.Join(names, ",") != "nowledge-mem,nowledge-mem-codex" {
		t.Fatalf("candidates: %+v", p.Candidates)
	}
	ok(t)(InstallPlugins(repo, []string{"nowledge-mem-codex"}, []string{"codex"}))
	there(t, filepath.Join(h, ".codex/skills/read-working-memory"))

	// a repository with Codex's marketplace alone, given by its file
	solo := t.TempDir()
	write(t, filepath.Join(solo, ".agents/plugins/marketplace.json"), `{"name":"m","plugins":[{"name":"nowledge-mem","source":{"source":"local","path":"./p"}}]}`)
	if err := os.Rename(nowledgeCodex(t), filepath.Join(solo, "p")); err != nil {
		t.Fatal(err)
	}
	p, err = ProbePlugins(filepath.Join(solo, ".agents/plugins/marketplace.json"))
	if err != nil || len(p.Candidates) != 1 || p.Candidates[0].Name != "nowledge-mem" || p.Marketplace != "m" {
		t.Fatalf("solo: %v %+v", err, p)
	}
}
