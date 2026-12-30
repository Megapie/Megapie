package gui

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

// The tray menu is in the page's language: the setting, or the system's
// when it follows the system (#301).
func TestTrayMenuLabels(t *testing.T) {
	was := systemLangOnce
	t.Cleanup(func() { systemLangOnce = was })
	zhSys := func() string { return "zh-Hans-CN" }
	enSys := func() string { return "en-US" }
	for _, c := range []struct {
		pref string
		sys  func() string
		want string
	}{
		{"zh", enSys, "zh"},
		{"en", zhSys, "en"},
		{"system", zhSys, "zh"},
		{"system", enSys, "en"},
		{"", func() string { return "zh_CN.UTF-8" }, "zh"},
		{"system", func() string { return "" }, "en"},
		// every Chinese system reads the Chinese there is
		{"system", func() string { return "zh-Hant-TW" }, "zh"},
		{"", func() string { return "zh_HK.UTF-8" }, "zh"},
		{"system", func() string { return "zh-SG" }, "zh"},
		// a system in a language magpie doesn't speak reads English
		{"system", func() string { return "ja-JP" }, "en"},
		{"", func() string { return "de_AT.UTF-8" }, "en"},
		{"system", func() string { return "ko-KR" }, "en"},
	} {
		systemLangOnce = c.sys
		if got := TrayLanguage(c.pref); got != c.want {
			t.Errorf("TrayLanguage(%q, %s) = %s, want %s", c.pref, c.sys(), got, c.want)
		}
	}
	zh := TrayMenuLabels("zh", "0.1.500", "", false)
	if zh != (TrayLabels{"打开 MegaPie", "暂停网关", "版本 0.1.500", "重启 MegaPie", "退出 MegaPie"}) {
		t.Errorf("zh: %+v", zh)
	}
	if l := TrayMenuLabels("zh", "0.1.500", "0.1.501", false); l.Restart != "重启以更新到 0.1.501" {
		t.Errorf("zh restart: %q", l.Restart)
	}
	en := TrayMenuLabels("en", "0.1.500", "0.1.501", false)
	if en != (TrayLabels{"Open MegaPie", "Pause Gateway", "Version 0.1.500", "Restart to Update to 0.1.501", "Quit MegaPie"}) {
		t.Errorf("en: %+v", en)
	}
	// paused, the menu's line resumes the gateway (me2seeks on X)
	for lang, want := range map[string]string{"en": "Resume Gateway", "zh": "恢复网关"} {
		if l := TrayMenuLabels(lang, "0.1.500", "", true); l.Pause != want {
			t.Errorf("%s paused: %q, want %q", lang, l.Pause, want)
		}
	}
}

// A language changed on the Settings page relabels the tray menu; a save
// that leaves it as it was doesn't.
func TestSettingsLangRelabelsTray(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	if err := settings.Save(settings.Settings{Lang: "en"}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	t.Cleanup(ObserveTray(TrayEvents{Menu: func() { calls++ }}))
	post := func(body string) {
		rec := httptest.NewRecorder()
		Handler(nil, nil).ServeHTTP(rec, httptest.NewRequest("POST", "/api/settings", strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	post(`{"theme":"dark","lang":"en"}`)
	if calls != 0 {
		t.Fatalf("relabelled %d times with the language unchanged", calls)
	}
	post(`{"theme":"dark","lang":"zh"}`)
	if calls != 1 {
		t.Fatalf("relabelled %d times after en → zh, want 1", calls)
	}
	if l := TrayMenuLabels(TrayLanguage(settings.Load().Lang), "1", "", false); l.Quit != "退出 MegaPie" {
		t.Fatalf("after the change the menu reads %+v", l)
	}
}
