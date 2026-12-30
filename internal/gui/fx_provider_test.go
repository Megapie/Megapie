package gui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/fx"
	"github.com/yetone/magpie/internal/settings"
)

func TestUsageAndTrayCurrency(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	fx.Reset()
	cache := fx.CachePath()
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(fx.Rate{CNYPerUSD: 7.25, At: time.Now().Add(-time.Hour)})
	if err := os.WriteFile(cache, b, 0o644); err != nil {
		t.Fatal(err)
	}
	fx.Reset()
	for _, c := range []struct {
		unit string
		rate float64
	}{{"cny", 7.25}, {"usd", 0}} {
		if err := settings.Save(settings.Settings{Currency: c.unit}); err != nil {
			t.Fatal(err)
		}
		if unit, rate := totalsCurrency(); unit != c.unit || rate != c.rate {
			t.Errorf("menu bar: %s at %v", unit, rate)
		}
		if s := state(); s.Settings.Currency != c.unit || (c.unit == "cny" && s.FX.Rate != c.rate) {
			t.Errorf("usage: %s at %v", s.Settings.Currency, s.FX.Rate)
		}
	}
}
