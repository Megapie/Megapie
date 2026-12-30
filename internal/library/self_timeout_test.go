package library

import (
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

func valueOf(o ordered, k string) (any, bool) {
	for _, e := range o {
		if e.k == k {
			return e.v, true
		}
	}
	return nil, false
}

func TestServerWithExplicitToolTimeout(t *testing.T) {
	self := &Server{Name: "magpie-settings", CallTimeout: 660, Transport: "stdio", Command: "/opt/magpie", Args: []string{"mcp", "settings"}}
	other := &Server{Name: "other", Transport: "stdio", Command: "x"}
	codex := &mcpFile{Format: fmtCodex}
	if v, ok := valueOf(codex.encode(self), "tool_timeout_sec"); !ok || v != 660 {
		t.Fatalf("Codex's entry: tool_timeout_sec = %v %v", v, ok)
	}
	if _, ok := valueOf(codex.encode(other), "tool_timeout_sec"); ok {
		t.Fatal("another server was given a tool timeout")
	}
	goose := &mcpFile{Format: fmtGoose}
	if v, _ := valueOf(goose.encode(self), "timeout"); v != 660 {
		t.Fatalf("Goose's entry: timeout = %v", v)
	}
	if v, _ := valueOf(goose.encode(other), "timeout"); v != 300 {
		t.Fatalf("Goose's default changed for another server: %v", v)
	}
	// what the user set is theirs
	for _, c := range []struct {
		f    *mcpFile
		key  string
		mine int64
	}{{codex, "tool_timeout_sec", 120}, {goose, "timeout", 900}} {
		got, ok := valueOf(c.f.merged(self, map[string]any{c.key: c.mine}), c.key)
		if !ok || got != c.mine {
			t.Errorf("%s: the user's %d became %v", c.key, c.mine, got)
		}
	}
}

func TestSyncGivesAnInstalledServerItsExplicitTimeout(t *testing.T) {
	h := sandbox(t)
	codex, goose := filepath.Join(h, ".codex", "config.toml"), filepath.Join(h, ".config", "goose", "config.yaml")
	s := Server{Name: "magpie-settings", CallTimeout: 660, Transport: "stdio", Command: "/opt/magpie", Args: []string{"mcp", "settings"}, Agents: []string{"codex", "goose"}}
	ok(t)(SaveServer("", s))
	installed := func(codexExtra, gooseTimeout string) {
		write(t, codex, "[mcp_servers.magpie-settings]\ncommand = \"/opt/magpie\"\nargs = [\"mcp\", \"settings\"]\n"+codexExtra)
		write(t, goose, "extensions:\n  magpie-settings:\n    enabled: true\n    name: magpie-settings\n    type: stdio\n    cmd: /opt/magpie\n    args:\n      - mcp\n      - settings\n    timeout: "+gooseTimeout+"\n")
	}
	want := func(what, file, key, val string) {
		t.Helper()
		if got := read(t, file); !regexp.MustCompile(`(?m)` + key + `[ :=]+` + val + `\s*$`).MatchString(got) {
			t.Errorf("%s: want %s %s in\n%s", what, key, val, got)
		}
	}
	installed("", "300")
	res, err := Sync()
	if err != nil || len(res.Problems) > 0 {
		t.Fatalf("%v %v", err, res)
	}
	if !slices.Contains(res.Changed, "codex") || !slices.Contains(res.Changed, "goose") {
		t.Fatalf("an installed entry was left as it was: changed %v", res.Changed)
	}
	want("Codex, written before", codex, "tool_timeout_sec", "660")
	want("Goose, still the old 300", goose, "timeout", "660")
	// the user's own values stay, and another sync changes nothing
	installed("tool_timeout_sec = 120\n", "900")
	if _, err := Sync(); err != nil {
		t.Fatal(err)
	}
	want("Codex, the user's", codex, "tool_timeout_sec", "120")
	want("Goose, the user's", goose, "timeout", "900")
	before := read(t, codex) + read(t, goose)
	if _, err := Sync(); err != nil || read(t, codex)+read(t, goose) != before {
		t.Fatalf("a second sync changed the files: %v", err)
	}
}
