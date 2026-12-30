package backup

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestSimpleGroupBackup(t *testing.T) {
	home(t)
	for _, id := range []string{"a", "b"} {
		if err := provider.Save(provider.Provider{ID: id, Name: id, Key: "test-" + id, Chat: "http://127.0.0.1:1/v1", Models: []string{"qwen"}}); err != nil {
			t.Fatal(err)
		}
	}
	mode, on := provider.Rotate, true
	if err := provider.ConfigureGroup("auto-qwen", []string{"b/qwen", "a/qwen"}, &mode, &on); err != nil {
		t.Fatal(err)
	}
	b, err := Collect(true, "test")
	if err != nil {
		t.Fatal(err)
	}
	data, err := Seal(b, "backup test")
	if err != nil {
		t.Fatal(err)
	}
	home(t)
	got, err := Open(data, "backup test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(got, All); err != nil {
		t.Fatal(err)
	}
	g, ms, ok := provider.FindGroup("auto/qwen")
	if !ok || len(ms) != 2 || ms[0].Provider.ID != "b" || ms[1].Provider.ID != "a" || g.Routing != provider.Rotate {
		t.Fatalf("restored group %q, enabled %t, routing %q, %d members", g.ID, ok, g.Routing, len(ms))
	}
}
