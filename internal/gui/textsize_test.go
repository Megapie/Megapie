package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

type zoomWindows struct {
	webHost
	sizes []int
}

func (z *zoomWindows) SetTextSize(n int) { z.sizes = append(z.sizes, n) }

// The text size is saved on its own, zooms the panel, and a save of the
// Settings page (which never sends it) leaves it as it is.
func TestTextSizeSetting(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	w := &zoomWindows{}
	srv := Handler(w, nil)
	post := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		return rec
	}
	rec := post("/api/settings/text-size", `{"size":125}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var got struct{ TextSize int }
	if json.Unmarshal(rec.Body.Bytes(), &got); got.TextSize != 125 || settings.Load().TextSize != 125 {
		t.Fatalf("answered %d, saved %d", got.TextSize, settings.Load().TextSize)
	}
	if len(w.sizes) != 1 || w.sizes[0] != 125 {
		t.Fatalf("windows zoomed to %v", w.sizes)
	}
	if rec := post("/api/settings/text-size", `{"size":133}`); rec.Code == http.StatusOK || settings.Load().TextSize != 125 || len(w.sizes) != 1 {
		t.Fatalf("a size not offered was taken: %d", rec.Code)
	}
	if rec := post("/api/settings", `{"theme":"dark","lang":"en"}`); rec.Code != http.StatusOK || settings.Load().TextSize != 125 {
		t.Fatalf("the Settings page's save changed the text size: %d %d", rec.Code, settings.Load().TextSize)
	}
	// the page is told it before it paints
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest("GET", "/boot.js", nil))
	if !strings.Contains(rec.Body.String(), `"textSize":125`) {
		t.Fatalf("boot.js: %s", rec.Body)
	}
}
