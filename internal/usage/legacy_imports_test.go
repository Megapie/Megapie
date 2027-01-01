package usage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadPluginServed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plugin-served.json")
	if served := readPluginServed(path); len(served) > 0 {
		t.Fatalf("read %v of no file", served)
	}
	if err := os.WriteFile(path, []byte(`{"plugin-call":1234567890}`), 0600); err != nil {
		t.Fatal(err)
	}
	if served := readPluginServed(path); len(served) != 1 || served["plugin-call"] != 1234567890 {
		t.Fatalf("read %v", served)
	}
}
