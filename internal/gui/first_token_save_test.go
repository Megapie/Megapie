package gui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestProviderFirstTokenSave(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := provider.Save(provider.Provider{ID: "ft-test", Name: "FT", Chat: "https://example.invalid/v1", Key: "k"}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	save := func(more string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/provider/save", strings.NewReader(`{"id":"ft-test","name":"FT","chat":"https://example.invalid/v1"`+more+`}`)))
		return w
	}
	for _, more := range []string{`,"firstToken":10`, `,"firstToken":null`, `,"firstToken":9999`, ``} {
		if w := save(more); w.Code != 200 {
			t.Fatalf("%s: %d %s", more, w.Code, w.Body)
		}
		checkNoRouteOptions(t, "ft-test")
	}
}
