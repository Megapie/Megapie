package codexcat

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCachedModelAgreesWithEntries(t *testing.T) {
	home := cacheHome(t, `{"etag":"W/\"a+magpie-0011\"","client_version":"0.171.0","models":[
		{"slug":"gpt-6","default_reasoning_level":"high"},
		{"slug":"gpt-hide","visibility":"hide"},
		{"slug":"odd","description":7,"default_reasoning_level":true},
		{"slug":"relay/glm-5"},
		{"slug":"mine","description":"Mine via MegaPie"},
		{"slug":7},
		{"display_name":"no slug"}]}`)

	entries := map[string]bool{}
	for _, e := range CacheEntries() {
		entries[e.(map[string]any)["slug"].(string)] = true
	}
	if len(entries) != 3 {
		t.Fatalf("own models: %v", entries)
	}
	for _, slug := range []string{"gpt-6", "gpt-hide", "odd", "relay/glm-5", "mine", "", "unknown"} {
		_, want := entries[slug]
		if got, version := CachedModel(slug); got != want || version != "0.171.0" {
			t.Errorf("%q: listed %t for %q, want %t for 0.171.0", slug, got, version, want)
		}
	}
	path := filepath.Join(home, ".codex", "models_cache.json")
	for _, tc := range []struct{ body, version string }{
		{`{"client_version":"0.172.0","models":[{"slug":"gpt-7"}]}`, "0.172.0"},
		{`{"client_version":7,"models":[{"slug":"gpt-7"}]}`, ""},
	} {
		if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if listed, v := CachedModel("gpt-7"); !listed || v != tc.version {
			t.Errorf("new model listed %t for %q, want true for %q", listed, v, tc.version)
		}
		if listed, v := CachedModel("gpt-6"); listed || v != tc.version {
			t.Errorf("old model listed %t for %q, want false for %q", listed, v, tc.version)
		}
	}
}

func TestCachedModelIgnoresVersionOfEmptyList(t *testing.T) {
	cacheHome(t, `{"client_version":"0.172.0","models":[{"slug":"mine","description":"Mine via MegaPie"}]}`)
	if listed, version := CachedModel("mine"); listed || version != "" {
		t.Fatalf("no own models, got listed %t for %q", listed, version)
	}
}

func TestCachedModelReadsOnce(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"etag":"W/\"a\"","models":[`)
	for i := range 60 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"slug":"gpt-%d","display_name":"GPT %d","priority":%d,"visibility":"list","base_instructions":%q}`, i, i, i, strings.Repeat("Follow the instructions. ", 400))
	}
	b.WriteString("]}")
	home := cacheHome(t, b.String())
	path := filepath.Join(home, ".codex", "models_cache.json")
	// a time old enough that the bytes aren't compared again on each read
	old := mustStat(t, path).ModTime().Add(-10 * time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if got := len(cachedModels().entries); got != 60 {
		t.Fatalf("listed %d", got)
	}
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	const n = 20
	for range n {
		if listed, _ := CachedModel("gpt-59"); !listed {
			t.Fatal("listing changed")
		}
		if entries := CacheEntries(); len(entries) != 60 {
			t.Fatalf("catalog reloaded with %d entries", len(entries))
		}
	}
	runtime.ReadMemStats(&m1)
	size := mustStat(t, path).Size()
	per := (m1.TotalAlloc - m0.TotalAlloc) / n
	t.Logf("file %d B; %d B allocated a read", size, per)
	if per > uint64(size)/20 {
		t.Fatalf("each read of an unchanged %d B cache allocated %d B: it is read and decoded again", size, per)
	}
}

func mustStat(t *testing.T, p string) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}

func TestCachedCatalogIsolatedBetweenClients(t *testing.T) {
	cacheHome(t, `{"models":[{"slug":"gpt-z","priority":1,"default_reasoning_level":"high"},{"slug":"gpt-a","priority":1}]}`)
	one := CacheEntries()
	if len(one) != 2 {
		t.Fatalf("expected two entries, got %v", one)
	}
	m := one[0].(map[string]any)
	m["priority"], m["visibility"] = 99, "hide"
	delete(m, "default_reasoning_level")
	other := CacheEntries()
	first := other[0].(map[string]any)
	if first["slug"] != "gpt-z" || first["priority"] != float64(1) || first["visibility"] != nil || first["default_reasoning_level"] != "high" {
		t.Errorf("modified order or metadata reached another client: %v", other)
	}
}
