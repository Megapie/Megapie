package gui

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestLibraryPluginIconsCacheBoundary(t *testing.T) {
	cfg := pluginsSandbox(t)
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	icon, err := provider.StoreIcon(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	const private = "private configuration outside the icon cache"
	if err := os.WriteFile(filepath.Join(cfg, "providers.json"), []byte(private), 0o600); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	get := func(name string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/icons/"+url.PathEscape(name), nil))
		return w
	}
	if w := get(strings.TrimPrefix(icon, "file:")); w.Code != http.StatusOK ||
		w.Header().Get("Content-Type") != "image/png" || !bytes.Equal(w.Body.Bytes(), data.Bytes()) {
		t.Fatalf("cached Library picture: status=%d, type=%q, body=%q", w.Code, w.Header().Get("Content-Type"), w.Body.Bytes())
	}
	for _, name := range []string{"../providers.json", `..\providers.json`, "../../providers.json", "providers.json", "0123456789abcdef.exe"} {
		if w := get(name); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), private) {
			t.Errorf("unsafe Library picture %q: status=%d body=%q", name, w.Code, w.Body.String())
		}
	}
}
