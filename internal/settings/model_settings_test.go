package settings

import (
	"encoding/json"
	"os"
	"testing"
)

func TestOldModelPreferencesLeaveOtherSettingsAlone(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	old := []byte(`{"theme":"dark","lang":"zh","reduceMotion":true,"memberModel":true,"replyModel":"vendor","noLoopGuard":true,"busyLoad":80,"conciseOutput":true,"contextCap":16384,"contextCapAll":true}`)
	if err := os.WriteFile(Path(), old, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadChecked()
	if err != nil {
		t.Fatal(err)
	}
	if s.Lang != "zh" || s.Theme != "dark" || !s.ReduceMotion || Shared().Lang != "zh" {
		t.Fatal("unrelated preferences were lost")
	}
	s.Lang = "en"
	if err := Save(s); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(Path())
	if err != nil {
		t.Fatal(err)
	}
	var disk map[string]any
	if err := json.Unmarshal(after, &disk); err != nil {
		t.Fatal(err)
	}
	if disk["lang"] != "en" || disk["theme"] != "dark" || disk["reduceMotion"] != true {
		t.Fatal("saved preferences changed")
	}
	for _, k := range []string{"memberModel", "replyModel", "noLoopGuard", "busyLoad", "conciseOutput", "contextCap", "contextCapAll"} {
		if _, ok := disk[k]; ok {
			t.Errorf("retired preference %s survived save", k)
		}
	}
}
