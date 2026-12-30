package plugin

import (
	"github.com/yetone/magpie/internal/testenv"
	"os"
	"testing"
)

func TestInstalledPageIsListed(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	if err := os.MkdirAll(Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ListPath(), []byte(`{"plugins":[{"spec":"/config/magpie-load","options":{"port":3555}}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	entries := Load().Plugins
	if len(entries) != 1 || entries[0].Spec != "/config/magpie-load" {
		t.Fatalf("installed pages: %v", entries)
	}
}
