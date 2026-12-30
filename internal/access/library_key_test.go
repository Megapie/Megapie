package access

import (
	"bytes"
	"os"
	"testing"
)

func TestRetiredLibraryGrant(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	id, secret := addKey(t, "remote")
	if _, err := Update("mcp-key", Change{Key: id, MCP: []string{"docs/find"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Update("library-key", Change{Key: id}); err == nil {
		t.Error("accepted a removed permission")
	}
	b, err := os.ReadFile(Path())
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.Replace(b, []byte("{"), []byte("{\"library\":\"any\","), 1)
	if err := os.WriteFile(Path(), b, 0600); err != nil {
		t.Fatal(err)
	}
	who, ok := Authenticate(secret)
	if !ok || who.Admin != "" || who.Usage || !who.MCPAllows("docs", "find") || who.MCPAllows("docs", "edit") {
		t.Fatal("retired grant changed the key's access")
	}
	if _, err := Update("rename-key", Change{Key: id, Name: "tool"}); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(Path())
	if err != nil || bytes.Contains(b, []byte("\"library\"")) {
		t.Fatalf("retired grant survived a save: %v", err)
	}
}
