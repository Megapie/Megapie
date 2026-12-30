package gui

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

func TestUsageArrangeOrder(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("APPDATA", filepath.Join(h, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(h, "AppData", "Local"))
	post := func(path, body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		Handler(nil, nil).ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	want := func(order []string) {
		t.Helper()
		s := settings.Load()
		if !slices.Equal(s.UsageOrder, order) {
			t.Fatalf("order %v, want %v", s.UsageOrder, order)
		}
	}
	post("/api/usage/arrange", `{"order":["kimi","codex"]}`)
	want([]string{"kimi", "codex"})
	post("/api/usage/arrange", `{"order":["codex","kimi"]}`)
	want([]string{"codex", "kimi"})
	post("/api/settings", `{"theme":"dark"}`)
	want([]string{"codex", "kimi"})
}

func TestUsageArrangeCardsHidden(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("APPDATA", filepath.Join(h, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(h, "AppData", "Local"))
	post := func(path, body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		Handler(nil, nil).ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	want := func(cards []string) {
		t.Helper()
		s := settings.Load()
		if !slices.Equal(s.UsageCardsHidden, cards) {
			t.Fatalf("cards hidden %v, want %v", s.UsageCardsHidden, cards)
		}
	}
	post("/api/usage/arrange", `{"cardsHidden":["stepfun|balance"," stepfun|balance","kimi|me@x|plan"]}`)
	want([]string{"stepfun|balance", "kimi|me@x|plan"})
	post("/api/settings", `{"theme":"dark"}`)
	want([]string{"stepfun|balance", "kimi|me@x|plan"})
	post("/api/usage/arrange", `{"order":["kimi","stepfun"]}`)
	want([]string{"stepfun|balance", "kimi|me@x|plan"})
	post("/api/usage/arrange", `{"cardsHidden":[]}`)
	want(nil)
}

// A provider's cards are shown inside another's on the Usage page's
// Overview (FrankYa25198244 on X: a relay's own quota source on the card
// of the provider it pays for), saved on its own beside the cards hidden,
// kept through a save of the Settings page and through settings.json; To
// "" shows them on their own again, and settings.json goes back to having
// no usageBound at all. One level only: never bound to itself, to one bound
// on, nor while others are inside its own card. Read from settings.json's
// bytes, so the test runs, and fails, on code without the field.
func TestUsageArrangeBound(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("APPDATA", filepath.Join(h, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(h, "AppData", "Local"))
	post := func(path, body string) int {
		t.Helper()
		rec := httptest.NewRecorder()
		Handler(nil, nil).ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		return rec.Code
	}
	bound := func() map[string]string {
		t.Helper()
		b, err := os.ReadFile(settings.Path())
		if err != nil {
			t.Fatal(err)
		}
		var f struct {
			UsageBound map[string]string `json:"usageBound"`
		}
		if err := json.Unmarshal(b, &f); err != nil {
			t.Fatal(err)
		}
		if f.UsageBound == nil && strings.Contains(string(b), `"usageBound"`) {
			t.Fatalf("settings.json keeps an empty usageBound: %s", b)
		}
		return f.UsageBound
	}
	want := func(m map[string]string) {
		t.Helper()
		if got := bound(); !maps.Equal(got, m) {
			t.Fatalf("usageBound %v, want %v", got, m)
		}
	}
	// an old settings.json, with none, saves with none
	if c := post("/api/usage/arrange", `{"cardsHidden":["stepfun|balance"]}`); c != http.StatusOK {
		t.Fatalf("cardsHidden: %d", c)
	}
	want(nil)
	if c := post("/api/usage/arrange", `{"bound":{"from":" relay-quota ","to":"relay"}}`); c != http.StatusOK {
		t.Fatalf("bound: %d", c)
	}
	want(map[string]string{"relay-quota": "relay"})
	post("/api/settings", `{"theme":"dark"}`)
	want(map[string]string{"relay-quota": "relay"})
	post("/api/usage/arrange", `{"cardsHidden":[]}`)
	want(map[string]string{"relay-quota": "relay"})
	if c := post("/api/usage/arrange", `{"bound":{"from":"kimi-usage","to":"kimi"}}`); c != http.StatusOK {
		t.Fatalf("second: %d", c)
	}
	for _, bad := range []string{
		`{"bound":{"from":"relay","to":"relay"}}`,       // itself
		`{"bound":{"from":"other","to":"relay-quota"}}`, // one bound on
		`{"bound":{"from":"relay","to":"kimi"}}`,        // relay-quota is inside relay's card
		`{"bound":{"from":"","to":"relay"}}`,            // nothing to bind
	} {
		if c := post("/api/usage/arrange", bad); c == http.StatusOK {
			t.Fatalf("%s was taken", bad)
		}
	}
	want(map[string]string{"relay-quota": "relay", "kimi-usage": "kimi"})
	post("/api/usage/arrange", `{"bound":{"from":"kimi-usage","to":""}}`)
	want(map[string]string{"relay-quota": "relay"})
	post("/api/usage/arrange", `{"bound":{"from":"relay-quota","to":""}}`)
	want(nil)
}
