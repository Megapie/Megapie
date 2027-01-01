package settings

import (
	"encoding/json"
	"os"
	"testing"
)

func TestOldRetryRulesDoNotChangeSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	writeRaw(t, `{"theme":"dark","retryCount":3,"retryCodes":"429,500-599","passCodes":"400-403","retryAfterCap":60,"refusalRetries":3,"keepHeldAfter":10}`)
	s, err := LoadChecked()
	if err != nil || s.Theme != "dark" {
		t.Fatalf("existing preferences lost, err %v", err)
	}
	if err := Save(s); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(Path())
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"retryCount", "retryCodes", "passCodes", "refusalRetries", "retryAfterCap", "keepHeldAfter"} {
		if _, ok := fields[k]; ok {
			t.Errorf("saved obsolete field %s", k)
		}
	}
}
