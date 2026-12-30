package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCodexRebuildsGeneratedCatalog(t *testing.T) {
	for _, scope := range []string{"default", "profile"} {
		t.Run(scope, func(t *testing.T) {
			home, _ := codexHome(t, "", "")
			list := filepath.Join(home, ".codex", "megapie-models.json")
			cx := codex(home)
			if scope == "profile" {
				if err := cx.Field("scope").Set(scope); err != nil {
					t.Fatal(err)
				}
				cx = codex(home)
			}
			set := func(model string) {
				t.Helper()
				if err := cx.Field("model").Set(model); err != nil {
					t.Fatal(err)
				}
			}
			stale := func() {
				t.Helper()
				writeFile(t, list, `{"models":[{"slug":"fake/m1","multi_agent_version":"v1","multi_agent_reasoning_effort":"xhigh","old_property":true}]}`)
			}
			fresh := func() {
				t.Helper()
				var cat struct {
					Models []map[string]any `json:"models"`
				}
				if err := json.Unmarshal([]byte(readFile(list)), &cat); err != nil {
					t.Fatal(err)
				}
				for _, m := range cat.Models {
					if m["slug"] != "fake/m1" {
						continue
					}
					for _, key := range []string{"multi_agent_version", "multi_agent_reasoning_effort", "old_property"} {
						if v, ok := m[key]; ok {
							t.Errorf("reused %s: %v", key, v)
						}
					}
					if m["base_instructions"] == nil || m["supports_parallel_tool_calls"] != true {
						t.Error("incomplete model")
					}
					return
				}
				t.Fatal("missing fake/m1")
			}
			set("fake/m1")
			stale()
			if err := provider.Save(provider.Provider{ID: "added", Name: "Added", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m2"}}); err != nil {
				t.Fatal(err)
			}
			SyncCatalog()
			if !strings.Contains(readFile(list), `"added/m2"`) {
				t.Fatal("sync didn't write the new model")
			}
			fresh()
			stale()
			set("added/m2")
			fresh()
			set("")
			fresh()
			stale()
			if err := cx.Disconnect(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(list); !os.IsNotExist(err) {
				t.Fatalf("catalog after disconnect: %v", err)
			}
			set("fake/m1")
			fresh()
		})
	}
}

func TestCodexCatalogRemovedWhenNothingAdded(t *testing.T) {
	home, _ := codexHome(t, "", "")
	list := filepath.Join(home, ".codex", "megapie-models.json")
	cx := codex(home)
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(list); err != nil {
		t.Fatal(err)
	}
	if err := cx.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(list); err == nil {
		t.Error("MegaPie's list stayed after it stepped out")
	}
}
