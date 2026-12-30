package cli

import (
	"encoding/json"
	"os"
	"testing"
)

// Keep the numeric icon group for the Windows app (#1777).
func TestWindowsIconIsResourceThree(t *testing.T) {
	b, err := os.ReadFile("../../build/windows/winres.json")
	if err != nil {
		t.Fatal(err)
	}
	var res map[string]map[string]json.RawMessage
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	groups := res["RT_GROUP_ICON"]
	if _, ok := groups["#3"]; !ok {
		names := []string{}
		for k := range groups {
			names = append(names, k)
		}
		t.Fatalf("RT_GROUP_ICON has %q, want the window's icon under \"#3\"", names)
	}
}
