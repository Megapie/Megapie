package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/testenv"
)

func TestBuiltinListShowsConfigBesideHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "ann")
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", home+"-backup")
	got, err := captureStdout(t, func() error { return builtinCmd([]string{"list"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, pluginrt.Path()) {
		t.Fatalf("expected the full path %q in %q", pluginrt.Path(), got)
	}
}
