//go:build !nogui

package gui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

func TestTimeRoutesKeepTheZone(t *testing.T) {
	sandboxHome(t)
	testenv.Zone(t, time.UTC)
	call := func(path, body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		Handler(nil, nil).ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	call("/api/settings/claude-warm-at", `{"user":"C@example.com","at":"08:00","zone":"Asia/Tokyo"}`)
	s := settings.Load()
	if s.ClockIn(settings.ClockClaudeWarmOf("c@example.com"), time.Local).String() != "Asia/Tokyo" || s.ClaudeWarmAtOf["c@example.com"] != "08:00" {
		t.Fatalf("zones kept: %v", s.ClockZones)
	}
	// set with no zone (an older page), each is on the computer's clock
	if err := provider.SetClaudeWarmAt("c@example.com", "07:00", ""); err != nil {
		t.Fatal(err)
	}
	if s := settings.Load(); s.ClockZones != nil {
		t.Fatalf("zones kept: %v", s.ClockZones)
	}
}
