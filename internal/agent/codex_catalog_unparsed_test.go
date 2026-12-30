package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Keep an unreadable file aside before replacing or removing it (#2263).
func TestUnparsedCodexCatalogKeptAside(t *testing.T) {
	home, _ := codexHome(t, "", "")
	list := filepath.Join(home, ".codex", "megapie-models.json")
	cx := codex(home)
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	// the file as it stands, broken the way a half-save or a sync conflict
	// leaves one: a cut before the last brace, no longer a catalog
	b := readFile(list)
	writeFile(t, list, b[:len(b)-2])

	// a provider added: the sync writes the list again
	if err := provider.Save(provider.Provider{ID: "added", Name: "Added", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m2"}}); err != nil {
		t.Fatal(err)
	}
	SyncCatalog()
	if !strings.Contains(readFile(list), `"added/m2"`) {
		t.Fatal("sync didn't write the new model")
	}
	if bad, _ := filepath.Glob(list + ".bad-*"); len(bad) == 0 {
		t.Fatalf("the unparsed list was written over with no copy kept")
	}

	// the list broken again, and magpie steps out: the file goes, but a
	// copy of what it held stays
	writeFile(t, list, b[:len(b)-2])
	if err := cx.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(list); err == nil {
		t.Error("a list MegaPie steps out of stayed")
	}
	if bad, _ := filepath.Glob(list + ".bad-*"); len(bad) == 0 {
		t.Fatalf("the unparsed list was removed with no copy kept")
	}
}
