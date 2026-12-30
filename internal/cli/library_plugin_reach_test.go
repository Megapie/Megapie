package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/testenv"
)

func TestLibraryPluginSaysWhoTakesIt(t *testing.T) {
	proj := projectSandbox(t)
	h := os.Getenv("HOME")
	testenv.Program(t, filepath.Join(h, "bin", "vibe"), "#!/bin/sh\n")
	putFile(t, filepath.Join(h, "bin", "vibe.exe"), "")
	putFile(t, filepath.Join(h, ".vibe/config.toml"), "")
	probe := filepath.Join(filepath.Dir(proj), "pkgs", "mcpprobe")
	putFile(t, filepath.Join(probe, ".mcp.json"), `{"mcpServers":{"docs":{"command":"echo"}}}`)

	out, err := pluginOut(t, "import", probe, "agents=claude,codex,vibe")
	if err != nil {
		t.Fatal(err)
	}
	vibe := "vibe not given anything: it has no place for MCP servers"
	for _, want := range []string{"mcpprobe is in the library → claude, codex\n", vibe} {
		if !strings.Contains(out, want) {
			t.Errorf("import doesn't say %q:\n%s", want, out)
		}
	}
	if out, err = pluginOut(t, "list"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mcpprobe 1 MCP server → claude, codex\n", vibe} {
		if !strings.Contains(out, want) {
			t.Errorf("list doesn't say %q:\n%s", want, out)
		}
	}
	if out, err = pluginOut(t, "agents", "mcpprobe", "vibe"); err != nil || !strings.Contains(out, vibe) {
		t.Errorf("agents doesn't say %q: %v\n%s", vibe, err, out)
	}
	if out, err = pluginOut(t, "list"); err != nil || !strings.Contains(out, "mcpprobe 1 MCP server → no agent") {
		t.Errorf("given to vibe alone: %v\n%s", err, out)
	}

	putFile(t, filepath.Join(probe, "skills/look/SKILL.md"), "---\nname: look\ndescription: Look first\n---\nLook.\n")
	if out, err = pluginOut(t, "update", "mcpprobe"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err = pluginOut(t, "agents", "mcpprobe", "claude,codex,vibe"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err = pluginOut(t, "list"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mcpprobe 1 skill, 1 MCP server → claude, codex, vibe\n", "vibe not given MCP servers: it has no place for MCP servers"} {
		if !strings.Contains(out, want) {
			t.Errorf("list doesn't say %q:\n%s", want, out)
		}
	}
	if out, err = pluginOut(t, "list", "--json"); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Plugins []struct {
			Agents []string
			Takes  []library.PluginTake
		}
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got.Plugins) != 1 {
		t.Fatalf("%v:\n%s", err, out)
	}
	p := got.Plugins[0]
	if !slices.Equal(p.Agents, []string{"claude", "codex", "vibe"}) || len(p.Takes) != 3 ||
		len(p.Takes[0].Gaps) != 0 || !p.Takes[2].Any || len(p.Takes[2].Gaps) != 1 || p.Takes[2].Gaps[0].Kind != "MCP server" {
		t.Errorf("--json: %+v", p)
	}
	if out, err = pluginOut(t, "off", "mcpprobe"); err != nil || strings.Contains(out, "not given") {
		t.Errorf("off: %v\n%s", err, out)
	}
}
