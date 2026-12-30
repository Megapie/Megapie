package gui

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestRemovedModelSettings(t *testing.T) {
	sandboxHome(t)
	if err := provider.Save(provider.Provider{ID: "studio", Name: "Studio", Chat: "http://127.0.0.1:1/v1", Key: "test", Models: []string{"gpt-image-1", "whisper-1", "tts-1", "gpt-4o"}}); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(settingsState())
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(b, &state); err != nil {
		t.Fatal(err)
	}
	for k := range state {
		for _, name := range []string{"vision", "speechToText", "textToSpeech", "imageGen", "videoGen", "imageResolution", "imageTimeout", "disabledModels", "disabledHits", "translate", "fallback", "codexNoDraw", "codexTitles", "codexDescriptions", "codexPredictions", "codexSuggestions", "codexMemories", "codexAutoReview", "codexImages", "codexImageModels", "codexCompactModel", "titleModels", "picksMissing"} {
			if strings.HasPrefix(k, name) {
				t.Errorf("settings still list %s", k)
			}
		}
	}
	h := Handler(nil, nil)
	for _, path := range []string{"settings/disabled-models", "settings/codex-draw", "settings/codex-titles", "settings/codex-descriptions", "settings/codex-suggestions", "settings/codex-auto-review", "settings/codex-predictions", "settings/codex-images", "pipelines/check", "library/market/translate"} {
		r := httptest.NewRequest("POST", "/api/"+path, strings.NewReader("{}"))
		r.RemoteAddr = "127.0.0.1:50000"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 404 && w.Code != 405 {
			t.Errorf("%s: %d %.90s", path, w.Code, w.Body.String())
		}
	}
}
