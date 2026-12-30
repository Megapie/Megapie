//go:build darwin && cgo

package darwin

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopLinksObjCOnce(t *testing.T) {
	dir := t.TempDir()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "build"), filepath.Join(dir, "build")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"go.mod":         "module github.com/yetone/magpie\n",
		"main.go":        "package main\nimport \"C\"\nimport _ \"github.com/yetone/magpie/other\"\nfunc main() {}\n",
		"other/other.go": "package other\nimport \"C\"\n",
		"main.m":         "", "other/other.m": "",
		"test cc": `#!/bin/sh
printf '%s\n' "$*" >> "$TRACE"
exec clang "$@"
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	trace := filepath.Join(dir, "trace")
	cmd := exec.Command("make", "-s", "-f", filepath.Join(root, "Makefile"), "build", "VERSION=test")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), `CC="`+filepath.Join(dir, "test cc")+`"`, "TRACE="+trace, "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make build: %v\n%s", err, out)
	}
	out, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if n := strings.Count(lines[len(lines)-1], "-lobjc"); n != 1 {
		t.Fatalf("desktop link received -lobjc %d times, want once", n)
	}
}
