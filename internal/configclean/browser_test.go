package configclean

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

func TestRetiredExtension(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", home)
	if err := os.MkdirAll(settings.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	put := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(settings.Dir(), name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	put("browser-key", "old")
	put("caller-keys.json", `[{"id":"old","name":"old","secret":"test-extension-legacy"},{"id":"scoped","browser":true,"secret":"test-extension-scoped"},{"id":"real","name":"MegaPie Browser","secret":"test-regular-preserved","readOnly":true}]`)
	put("library.json", `{"mcp":[{"name":"renamed","command":"/some/dir/magpie","args":["mcp","browser"]},{"name":"other","command":"other","args":["mcp","browser"]},{"name":"magpie-browser","url":"https://example.org/mcp"}],"other":"kept"}`)
	for _, secret := range []string{"test-extension-legacy", "test-extension-scoped"} {
		if _, ok := access.Authenticate(secret); ok {
			t.Errorf("retired credential accepted before cleanup")
		}
	}
	for range 2 {
		if _, err := access.Update("add-key", access.Change{Name: "test", Browser: true}); err == nil {
			t.Fatal("accepted obsolete browser key")
		}
		if err := Run(); err != nil {
			t.Fatal(err)
		}
		list, err := access.List()
		if err != nil || len(list) != 1 || list[0].ID != "real" || !list[0].ReadOnly {
			t.Fatal("expected only the regular read-only key", err)
		}
		b, err := os.ReadFile(access.Path())
		if err != nil || strings.Contains(string(b), "test-extension") {
			t.Fatal("retired credentials still persisted", err)
		}
		b, err = os.ReadFile(filepath.Join(settings.Dir(), "library.json"))
		if err != nil || strings.Contains(string(b), "renamed") || !strings.Contains(string(b), "magpie-browser") || !strings.Contains(string(b), "other") || !strings.Contains(string(b), "example.org") || !strings.Contains(string(b), "kept") {
			t.Fatal("unexpected MCP cleanup", err)
		}
	}
}

func TestCleanCallerKeysUsesRuntimeIdentity(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(settings.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	raw := `[{"id":"extension","Browser":true,"secret":"retired"},{"id":"local","readOnly":true,"future":{"level":42}}]`
	if err := os.WriteFile(access.Path(), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		keys, err := access.List()
		if err != nil || len(keys) != 1 || keys[0].ID != "local" || !keys[0].ReadOnly {
			t.Fatal("only the original read-only key should be listed", err)
		}
		if err := Run(); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(access.Path())
		if err != nil || strings.Contains(string(b), "retired") || !strings.Contains(string(b), "future") || !strings.Contains(string(b), "42") {
			t.Fatal("cleanup disagrees with key list or lost an unknown field", err)
		}
	}
}

func TestCleanPreservesUnreadableKey(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(settings.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	raw := `[{"id":"one","browser":true},{"id":"two","readOnly":"invalid","redact":"on"}]`
	if err := os.WriteFile(access.Path(), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Run(); err == nil {
		t.Fatal("expected the unreadable permission to be reported")
	}
	if b, err := os.ReadFile(access.Path()); err != nil || string(b) != raw {
		t.Fatal("an unreadable caller key was overwritten", err)
	}
}
