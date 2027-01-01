package settings

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/lastgood"
)

func dockHome(t *testing.T) {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	lastgood.Reset()
	t.Cleanup(lastgood.Reset)
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestRetiredWindowOptions(t *testing.T) {
	dockHome(t)
	if err := os.WriteFile(Path(), []byte(`{"theme":"dark","dock":true,"dockWindow":true,"dockNever":true,"dockSettled":true,"onTop":true,"window":[960,720],"windowAt":[-1440,120],"windowMaximised":true,"lightweight":true,"gpuRendering":false,"reduceMotion":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Save(Load()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(Path())
	if s := Load(); err != nil || s.Theme != "dark" || !s.ReduceMotion {
		t.Fatalf("saved window settings: %s %v", b, err)
	}
	for _, prefix := range []string{`"dock`, `"onTop"`, `"window"`, `"windowAt"`, `"windowMaximised"`, `"lightweight"`, `"gpuRendering"`} {
		if bytes.Contains(b, []byte(prefix)) {
			t.Errorf("saved retired option %s", prefix)
		}
	}
}
