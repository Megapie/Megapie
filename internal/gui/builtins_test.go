package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/pluginrt"
	_ "github.com/yetone/magpie/plugins/all"
)

func builtinHome(t *testing.T) http.Handler {
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	return Handler(nil, nil)
}

func postBuiltin(h http.Handler, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/plugins/builtin", strings.NewReader(body)))
	return rec
}

// A switch is kept in plugins.yml as the user's own choice and the
// runtime follows it; one in use is refused off and stays on; an unknown
// one is refused.
func TestBuiltinSwitch(t *testing.T) {
	h := builtinHome(t)
	if _, err := pluginrt.Settle(); err != nil {
		t.Fatal(err)
	}
	list := builtinsState()
	if len(list) != 5 {
		t.Fatalf("registered %d built-ins, want 5", len(list))
	}
	for _, b := range list {
		want := b.ID == "usage"
		if b.On != want || (b.State == pluginrt.Active) != want {
			t.Errorf("a new install: %s active=%v state=%v, want %v", b.ID, b.On, b.State, want)
		}
	}
	if err := pluginrt.Clean(); err != nil {
		t.Fatal(err)
	}
	if f, _, err := pluginrt.Load(); err != nil || f.Preset != pluginrt.PresetCore {
		t.Fatalf("after cleaning: %+v %v", f, err)
	}
	if err := pluginrt.SetPreset(pluginrt.PresetEssentials); err != nil {
		t.Fatal(err)
	}
	if rec := postBuiltin(h, `{"id":"library","on":true}`); rec.Code != http.StatusOK {
		t.Fatalf("library on: %d %s", rec.Code, rec.Body)
	} else {
		var out []builtinJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		all := 5
		if len(out) != all {
			t.Fatalf("the built-ins: %+v", out)
		}
		for _, b := range out {
			if b.On != (b.ID == "library" || b.ID == "usage") || b.On != (b.State == pluginrt.Active) {
				t.Fatalf("after library on: %+v", out)
			}
		}
	}
	if !pluginrt.Running().Active("library") || pluginrt.Running().Active("sessions") {
		t.Fatalf("the runtime: %+v", pluginrt.Running().Statuses())
	}
	if rec := postBuiltin(h, `{"id":"nope","on":true}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("an unknown plugin: %d", rec.Code)
	}
	for _, id := range []string{"budget", "middleware", "otel", "redact", "search", "skydive", "tools"} {
		if rec := postBuiltin(h, `{"id":"`+id+`","on":true}`); rec.Code != http.StatusBadRequest {
			t.Errorf("removed plugin %s accepted: %d", id, rec.Code)
		}
	}
}

// A plugins.yml that doesn't parse leaves every plugin on, says so, and
// no switch writes over it.
func TestBuiltinBrokenFile(t *testing.T) {
	h := builtinHome(t)
	if err := os.MkdirAll(filepath.Dir(pluginrt.Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pluginrt.Path(), []byte("plugins: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, b := range builtinsState() {
		if b.Broken == "" {
			t.Fatalf("not told broken: %+v", b)
		}
	}
	if rec := postBuiltin(h, `{"id":"library","on":false}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("switched over a broken file: %d", rec.Code)
	}
	if b, _ := os.ReadFile(pluginrt.Path()); string(b) != "plugins: [\n" {
		t.Fatalf("written over: %q", b)
	}
}

// boot.js reports the fresh install and the user-selected preset before first paint.
func TestBootSaysBuiltinsOff(t *testing.T) {
	h := builtinHome(t)
	boot := func() string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/boot.js", nil))
		return rec.Body.String()
	}
	if _, err := pluginrt.Settle(); err != nil {
		t.Fatal(err)
	}
	if b := boot(); !strings.Contains(b, `"featuresOff":["gateway","groups","library","warmups"]`) {
		t.Fatalf("an install as it starts: %s", b)
	}
	if err := pluginrt.SetPreset(pluginrt.PresetEssentials); err != nil {
		t.Fatal(err)
	}
	if err := pluginrt.Set("library", true); err != nil {
		t.Fatal(err)
	}
	off := `"featuresOff":["gateway","groups","warmups"]`
	if b := boot(); !strings.Contains(b, off) {
		t.Fatalf("Essentials picked: %s", b)
	}
}

func TestBootOmitsSidebarGateway(t *testing.T) {
	h := builtinHome(t)
	t.Setenv("MAGPIE_ADDR", "0.0.0.0:3483")
	t.Setenv("MAGPIE_PUBLIC_URL", "http://nas.local:3425")
	prev := served.Swap(gateway.New())
	t.Cleanup(func() { served.Store(prev) })
	for _, on := range []bool{false, true} {
		if on {
			if w := postBuiltin(h, `{"id":"gateway","on":true}`); w.Code != 200 {
				t.Fatal(w.Body)
			}
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/boot.js", nil))
		if b := rec.Body.String(); rec.Code != 200 || !strings.Contains(b, "bootPrefs") || strings.Contains(b, "sideGateway") || strings.Contains(b, "nas.local") || strings.Contains(b, ":3483") {
			t.Errorf("sharing %t, unexpected boot script %d: %s", on, rec.Code, b)
		}
	}
}

// A plugin's settings are set only as their schema allows, kept in
// plugins.yml, and handed to the page in boot.js; a request says on or
// config, not both.
func TestBuiltinConfig(t *testing.T) {
	h := builtinHome(t)
	if w := postBuiltin(h, `{"id":"gateway","on":true}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if _, err := pluginrt.Settle(); err != nil {
		t.Fatal(err)
	}
	gw := func() builtinJSON {
		for _, b := range builtinsState() {
			if b.ID == "gateway" {
				return b
			}
		}
		t.Fatal("no gateway plugin")
		return builtinJSON{}
	}
	if b := gw(); b.Schema == nil || b.Schema.Properties["callsPage"] == nil || b.Config["callsPage"] != int64(20) {
		t.Fatalf("before: %+v", b)
	}
	if rec := postBuiltin(h, `{"id":"gateway","config":{"callsPage":50}}`); rec.Code != http.StatusOK {
		t.Fatalf("50: %d %s", rec.Code, rec.Body)
	}
	if b := gw(); b.Config["callsPage"] != int64(50) || !b.On {
		t.Fatalf("after 50: %+v", b)
	}
	for _, bad := range []string{
		`{"id":"gateway","config":{"callsPage":30}}`,
		`{"id":"gateway","config":{"other":1}}`,
		`{"id":"gateway","on":true,"config":{"callsPage":10}}`,
		`{"id":"gateway"}`,
		`{"id":"library","config":{"callsPage":10}}`,
	} {
		if rec := postBuiltin(h, bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", bad, rec.Code, rec.Body)
		}
	}
	if b := gw(); b.Config["callsPage"] != int64(50) {
		t.Fatalf("a refused one written: %+v", b)
	}
	if rec := postBuiltin(h, `{"id":"library","config":{"hide":"hooks,env"}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("legacy hide accepted as a switch: %d %s", rec.Code, rec.Body)
	}
	if rec := postBuiltin(h, `{"id":"library","config":{"disabled":"hooks,env"}}`); rec.Code != http.StatusOK {
		t.Fatalf("library disabled: %d %s", rec.Code, rec.Body)
	}
	record := httptest.NewRecorder()
	h.ServeHTTP(record, httptest.NewRequest("GET", "/boot.js", nil))
	if strings.Contains(record.Body.String(), `"library":{"disabled"`) {
		t.Error("disabled plugin settings sent to the window")
	}
	if rec := postBuiltin(h, `{"id":"library","on":true}`); rec.Code != http.StatusOK {
		t.Fatalf("library on: %d %s", rec.Code, rec.Body)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/boot.js", nil))
	if !strings.Contains(rec.Body.String(), `"pluginConfig":{"gateway":{"callsPage":50},"library":{"disabled":"hooks,env"}}`) {
		t.Fatalf("boot.js: %s", rec.Body)
	}
}

// Every file a built-in plugin says it has is on disk, loaded by the page
// and named with its hash so a new one isn't read from the cache: a script
// after the kernel and before app.js, which looks for its pages, a
// stylesheet in the head with the others.
func TestBuiltinClientsLoaded(t *testing.T) {
	page, err := os.ReadFile("assets/index.html")
	if err != nil {
		t.Fatal(err)
	}
	src := string(page)
	at := func(name string) int {
		tag := `<script src="` + name + `"></script>`
		if strings.HasPrefix(name, "plugins/library/") && strings.HasSuffix(name, ".js") && name != "plugins/library/entry.js" {
			tag = `<script data-src="` + name + `"></script>`
		}
		if name == "plugins/library/library.css" {
			tag = `<link rel="stylesheet" data-href="` + name + `">`
		} else if strings.HasSuffix(name, ".css") {
			tag = `<link rel="stylesheet" href="` + name + `">`
		}
		i := strings.Index(src, tag)
		if i < 0 {
			t.Fatalf("index.html doesn't load %s", name)
		}
		return i
	}
	kernel, app, start := at("kernel.js"), at("app.js"), at("start.js")
	if kernel > app || app > start {
		t.Fatal("kernel.js, app.js and start.js out of order")
	}
	n := 0
	for _, m := range pluginrt.Registered() {
		for _, c := range m.Client {
			name := "plugins/" + m.ID + "/" + c
			if _, err := os.Stat(filepath.Join("assets", name)); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			attr := "src"
			if strings.HasSuffix(name, ".css") {
				attr = "href"
				if i := at(name); i > strings.Index(src, "</head>") {
					t.Errorf("%s isn't in the head", name)
				}
			} else if c == "page.js" || c == "settings.js" {
				// a page's code that runs on app.js's helpers: after app.js,
				// before start.js shows the first page
				if i := at(name); i < app || i > start {
					t.Errorf("%s isn't between app.js and start.js", name)
				}
			} else if i := at(name); i < kernel || i > app {
				t.Errorf("%s isn't between kernel.js and app.js", name)
			}
			if !strings.Contains(string(versionedPage(page)), attr+`="`+name+`?v=`) {
				t.Errorf("%s isn't named with its hash", name)
			}
			n++
		}
	}
	if n == 0 {
		t.Fatal("no plugin has a script")
	}
}

// Every string of every built-in plugin is said in Chinese.
func TestBuiltinsTranslated(t *testing.T) {
	src, err := os.ReadFile("assets/i18n.js")
	if err != nil {
		t.Fatal(err)
	}
	_, block, ok := strings.Cut(string(src), "\n  zh: {\n")
	if !ok {
		t.Fatal("no zh block")
	}
	block, _, _ = strings.Cut(block, "\n  },")
	for _, m := range pluginrt.Registered() {
		says := []string{m.Name, m.Sub, m.One, m.Many}
		if sc := m.Schema(); sc != nil {
			for _, p := range sc.Properties {
				says = append(says, p.Title, p.Description)
			}
		}
		for _, s := range says {
			if s == "" {
				continue
			}
			k, _ := json.Marshal(s)
			if !strings.Contains(block, "\n    "+string(k)+": ") {
				t.Errorf("zh doesn't say %s", k)
			}
		}
	}
}

// A built-in with settings says where they are, and its page on or off,
// for its row to go to both (netube99 on X: masking's switch, settings and
// page didn't name each other)
func TestBuiltinSaysWhereItsSettingsAre(t *testing.T) {
	builtinHome(t)
	if _, err := pluginrt.Settle(); err != nil {
		t.Fatal(err)
	}
	want := map[string][3]string{
		"gateway": {"", "gateway", ""},
		"library": {"", "library", ""},
		"groups":  {"", "", "groups"},
		"warmups": {"", "", "providers"},
	}
	for _, b := range builtinsState() {
		w, ok := want[b.ID]
		if !ok {
			continue
		}
		delete(want, b.ID)
		if got := [3]string{b.SetAt, b.Page, b.Opens}; got != w {
			t.Errorf("%s (on %v): %q, want %q", b.ID, b.On, got, w)
		}
	}
	if len(want) > 0 {
		t.Errorf("not listed: %v", want)
	}
}

func TestRemovedPluginRoutes(t *testing.T) {
	h := builtinHome(t)
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/skydive"}, {"GET", "/api/masking/summary"}, {"GET", "/api/privacy-model"},
		{"GET", "/api/remote"}, {"POST", "/api/remote"}, {"POST", "/api/remote/forget"},
		{"POST", "/api/window/ontop"}, {"POST", "/api/settings/join"}, {"POST", "/api/settings/search-api"}, {"POST", "/api/settings/redact-actions"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}")))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: got %d, want 404", tc.method, tc.path, rec.Code)
		}
	}
}

func TestBuiltinCoreRouting(t *testing.T) {
	h := builtinHome(t)
	if _, err := pluginrt.Settle(); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/boot.js", nil))
		if w.Code != 200 {
			t.Fatalf("boot: %d", w.Code)
		}
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		for _, name := range []string{"gateway", "usage", "routing", "library"} {
			want := name == "usage"
			if strings.Contains(w.Body.String(), "plugins/"+name+"/client.js") != want {
				t.Errorf("want %s assets=%v", name, want)
			}
		}
		for _, asset := range []string{"routing/client.js", "routing/routing.css"} {
			if !strings.Contains(w.Body.String(), asset) {
				t.Errorf("missing core %s", asset)
			}
		}
		for _, path := range []string{"/api/groups", "/api/library"} {
			w = httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			if w.Code != http.StatusNotFound {
				t.Errorf("%s: got %d with optional plugins off", path, w.Code)
			}
		}
	}
	check()
	for _, id := range []string{"routing", "rotation"} {
		if w := postBuiltin(h, `{"id":"`+id+`","on":false}`); w.Code != http.StatusBadRequest {
			t.Fatalf("%s switch: %d %s", id, w.Code, w.Body)
		}
		if err := pluginrt.Set(id, false); err != nil {
			t.Fatal(err)
		}
	}
	check()
	if err := pluginrt.Clean(); err != nil {
		t.Fatal(err)
	}
	check()
	if w := postBuiltin(h, `{"id":"groups","on":true}`); w.Code != 200 {
		t.Fatalf("groups on: %s", w.Body)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/groups", nil))
	if w.Code != 200 {
		t.Errorf("groups enabled: %d", w.Code)
	}
}
