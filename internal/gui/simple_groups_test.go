package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func testGroupRoutes(t *testing.T, mux *http.ServeMux) {
	t.Helper()
	previous := pageShown
	pageShown = func(id string) bool { return id == "groups" || previous(id) }
	t.Cleanup(func() { pageShown = previous })
	groupRoutes(mux)
}

func TestSimpleGroupAPI(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for _, id := range []string{"a", "b"} {
		if err := provider.Save(provider.Provider{ID: id, Name: id, Key: "secret-test-key", Chat: "http://127.0.0.1:1/v1", Models: []string{"qwen"}}); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	testGroupRoutes(t, mux)
	req := func(action, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		method := "POST"
		if action == "" {
			method = "GET"
		}
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/groups"+action, strings.NewReader(body)))
		if strings.Contains(w.Body.String(), "secret-test-key") {
			t.Fatal("key leaked")
		}
		return w
	}
	state := func(action, body string) groupJSON {
		w := req(action, body)
		var response groupsJSON
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil || len(response.Groups) != 1 {
			t.Fatalf("state: %d %s", w.Code, w.Body)
		}
		return response.Groups[0]
	}
	g := state("", "")
	if !g.Disabled || g.ID != "auto-qwen" {
		t.Fatalf("discovered %+v", g)
	}
	g = state("/save", `{"id":"auto-qwen","routing":"rotate","on":true,"members":["b/qwen","a/qwen"]}`)
	if g.Disabled || !g.Ready || g.Routing != "rotate" || g.Members[0] != "b/qwen" {
		t.Fatalf("enabled %+v", g)
	}
	for _, pair := range []string{`"routing":"fast"`, `"routing":"cheap"`, `"rules":[]`, `"members":["b/other"]`, `"members":[]`, `"members":["a/qwen","a/qwen"]`} {
		if w := req("/save", `{"id":"auto-qwen",`+pair+`}`); w.Code < 400 {
			t.Fatalf("accepted %s", pair)
		}
	}
	for _, path := range []string{"/patterns", "/import", "/share", "/history", "/plan", "/replay", "/pick", "/new", "/template", "/defaults"} {
		if w := req(path, "{}"); w.Code != 404 {
			t.Errorf("%s still responded: %d", path, w.Code)
		}
	}
	if g = state("", ""); g.Disabled || g.Routing != "rotate" || g.Members[0] != "b/qwen" {
		t.Fatalf("changed after refused save: %+v", g)
	}
}
