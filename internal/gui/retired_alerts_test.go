//go:build !nogui

package gui

import (
	"net/http"
	"net/http/httptest"
	"os"

	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

func TestRemovedSettingsAndRoutes(t *testing.T) {
	sandboxHome(t)
	if err := settings.Save(settings.Settings{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.Path(), []byte(`{"usageAlert":80,"balanceAlert":5,"resetReminder":12,"turnDoneAlert":60,"telegramAPI":"https://example.org","telegramToken":"12345:token","telegramChat":"12345","barkDaily":"12:00","restoreOnQuit":true,"accent":"#ff1234","wallpaper":123,"noSavings":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	h := Handler(nil, nil)
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest("GET", "/api/settings", nil))
	if r.Code != 200 {
		t.Fatal(r.Code)
	}
	for _, key := range []string{"usageAlert", "balanceAlert", "resetReminder", "turnDoneAlert", "telegramAPI", "telegramChat", "telegramSet", "barkDaily", "accent", "wallpaper", "restoreOnQuit", "noSavings", "telegramToken"} {
		if strings.Contains(r.Body.String(), `"`+key+`"`) {
			t.Errorf("retired field %s still visible", key)
		}
	}
	for _, path := range []string{"settings/bark", "settings/alert-channels", "bark/test", "alert-channels/test", "profile/save", "appearance/wallpaper", "settings/savings", "settings/panel-shortcut", "appearance/folder"} {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest("POST", "/api/"+path, strings.NewReader("{}")))
		if r.Code != http.StatusNotFound && r.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s still handled: %d", path, r.Code)
		}
	}
	for _, path := range []string{"/api/groups/savings", "/api/groups/saved", "/api/groups/saved/proof"} {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest("GET", path, nil))
		if r.Code != http.StatusNotFound && r.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s still handled: %d", path, r.Code)
		}
	}
}
