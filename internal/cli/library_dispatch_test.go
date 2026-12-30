package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/pluginrt"
)

func TestLibraryDispatch(t *testing.T) {
	projectSandbox(t)
	putFile(t, pluginrt.Path(), "preset: all\nsettled: 1\nplugins:\n  - id: library\n    enabled: true\n")
	file := filepath.Join(t.TempDir(), "shared.md")
	const want = "Use the project toolchain.\n"
	putFile(t, file, want)
	if _, err := captureStdout(t, func() error { return run([]string{"library", "instructions", "set", file}) }); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"library", "lib"} {
		got, err := captureStdout(t, func() error { return run([]string{name, "instructions"}) })
		if err != nil || got != want {
			t.Fatalf("%s instructions: %q, %v", name, got, err)
		}
	}
	if !strings.Contains(mainUsage(), "megapie library ") {
		t.Fatal("library missing from help")
	}
}

func TestLibraryDispatchDisabled(t *testing.T) {
	projectSandbox(t)
	for _, tc := range []struct{ row, command string }{
		{"enabled: false", "lib sync"},
		{"config: {disabled: instructions}", "library instructions agents none"},
		{"config: {disabled: mcp}", "lib mcp add demo echo"},
		{"config: {disabled: skills}", "library project skill add . pdf"},
		{"config: {disabled: plugins}", "lib plugin list"},
		{"config: {disabled: mcp}", "library native copy example"},
		{"config: {disabled: skills}", "lib check --json found-skill pdf"},
	} {
		putFile(t, pluginrt.Path(), "preset: all\nsettled: 1\nplugins:\n  - id: library\n    "+tc.row+"\n")
		if err := run(strings.Fields(tc.command)); err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Errorf("%s: %v", tc.command, err)
		}
	}
}
