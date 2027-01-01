package settingsapi

import (
	"encoding/json"
	"testing"
)

func TestRemovedSettingKeys(t *testing.T) {
	home(t)
	for _, k := range []string{"vision", "visionEffort", "imageGen", "videoGen", "speechToText", "textToSpeech", "imageTimeout", "imageResolution", "translate", "translateOK", "translateSkills", "groupDraft", "groupDraftEffort", "fallback", "disabledModels",
		"lightweight", "gpuRendering", "window", "windowAt", "windowMaximised"} {
		if Known(k) {
			t.Errorf("listed %s", k)
		}
		if err := Set(k, json.RawMessage("null")); err == nil {
			t.Errorf("accepted %s", k)
		}
	}
}
