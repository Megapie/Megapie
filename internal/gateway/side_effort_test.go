package gateway

import (
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

// A level that isn't one is refused, so a typo doesn't go to a vendor.
func TestSideEffortChecked(t *testing.T) {
	fresh(t)
	st := settings.Load()
	st.DesktopSubagentEffort = "hard"
	if err := settings.Save(st); err == nil {
		t.Fatal("a level that isn't one was saved")
	}
	st.DesktopSubagentEffort = "max"
	if err := settings.Save(st); err != nil {
		t.Fatal(err)
	}
	if got := settings.Load(); got.DesktopSubagentEffort != "max" {
		t.Fatalf("saved %+v", got)
	}
}
