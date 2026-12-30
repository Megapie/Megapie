package stats

import (
	"context"
	"encoding/json"
	"github.com/yetone/magpie/internal/settings"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestBrowseAnonymouslyAndLike(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/plugins/stats":
			w.Write([]byte(`{"plugins":{"a":{"users":8}}}`))
		case "POST /api/plugins/like":
			var body struct {
				ID, Plugin string
				On         bool
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.ID) != 32 || body.Plugin != "github:alice/tagged" || !body.On {
				t.Error("wrong like")
			}
			w.Write([]byte(`{"likes":7}`))
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
	}))
	defer server.Close()
	t.Setenv("MAGPIE_SITE_HOST", server.URL)
	board, err := PluginCounts(context.Background())
	if err != nil || board.Plugins["a"].Users != 8 {
		t.Fatalf("public stats: %v %v", board, err)
	}
	if _, err := os.Stat(filepath.Join(settings.Dir(), "install-id")); !os.IsNotExist(err) {
		t.Fatal("browsing generated an install ID")
	}
	if n, err := Like(context.Background(), "github:alice/tagged", true); err != nil || n != 7 {
		t.Fatalf("like: %d %v", n, err)
	}
}
