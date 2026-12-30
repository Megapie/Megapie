package gui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

func TestCodexSettingsLeaveSubagentsToClient(t *testing.T) {
	h := sandboxHome(t)
	cfg := filepath.Join(h, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	const native = "[agents]\ndefault_subagent_model = \"own\"\ndefault_subagent_reasoning_effort = \"high\"\n"
	if err := os.WriteFile(cfg, []byte(native), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(settings.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.Path(), []byte(`{"codexAgentsV1":true,"codexSubagentModel":"fake/m2","theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := Handler(nil, nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("GET", "/api/settings", nil))
	var prefs map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &prefs) != nil || prefs["theme"] != "dark" {
		t.Fatalf("settings: %d %.240s", w.Code, w.Body.String())
	}
	for _, key := range []string{"codexAgentsV1", "codexSubagentModel"} {
		if _, ok := prefs[key]; ok {
			t.Errorf("unexpected setting %q", key)
		}
	}
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, httptest.NewRequest("POST", "/api/settings/codex-agents-v1", strings.NewReader(`{"on":true}`)))
	if w.Code != 404 && w.Code != 405 {
		t.Errorf("removed switch returned %d", w.Code)
	}
	for _, key := range []string{"subagent", "subagent_model", "subagent_effort"} {
		w := httptest.NewRecorder()
		body := `{"agent":"codex","field":"` + key + `","value":"fake/m2"}`
		srv.ServeHTTP(w, httptest.NewRequest("POST", "/api/set", strings.NewReader(body)))
		if w.Code != 400 || !strings.Contains(w.Body.String(), "unknown field") {
			t.Errorf("%s: %d %.240s", key, w.Code, w.Body.String())
		}
	}
	if got, err := os.ReadFile(cfg); err != nil || string(got) != native {
		t.Fatalf("native settings: %v %s", err, got)
	}
	if err := settings.Save(settings.Load()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(settings.Path())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "codexAgentsV1") || strings.Contains(string(raw), "codexSubagentModel") {
		t.Fatal("removed settings persisted on save")
	}
}
