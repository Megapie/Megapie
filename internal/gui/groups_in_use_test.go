package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// The editor's Remove and the one of several, on a provider a setting is on
// a model of (#11601): refused, with the setting's place told apart as for a
// group; of several, the others go.
func TestProviderDeleteOneInUse(t *testing.T) {
	sandboxHome(t)
	was := provider.AgentHere
	provider.AgentHere = func(id string) bool { return id == "dsh" || id == "claude-desktop" }
	t.Cleanup(func() { provider.AgentHere = was })
	for _, id := range []string{"a", "b", "c"} {
		if err := provider.Save(provider.Provider{ID: id, Name: "Relay " + id, Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m"}}); err != nil {
			t.Fatal(err)
		}
	}
	s := settings.Load()
	s.DesktopSubagentModel, s.DshCompactModel = "a/m", "a/m"
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	post := func(path, body string) (int, []byte) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(body)))
		return w.Code, w.Body.Bytes()
	}
	named := func(what string, used []provider.Used) {
		t.Helper()
		if len(used) != 1 || used[0].Name != "Relay a" || len(used[0].Places) != 2 ||
			used[0].Places[0].Label != "subagent model" || used[0].Places[1].Label != "compaction model" {
			t.Errorf("%s: used %+v", what, used)
		}
	}
	for _, r := range [][2]string{{"/api/provider/delete", `{"id":"a"}`}, {"/api/providers/delete", `{"ids":["a"]}`}} {
		code, b := post(r[0], r[1])
		var out struct{ Error, Used string }
		if err := json.Unmarshal(b, &out); err != nil || code == 200 || !strings.Contains(out.Error, "Relay a is used by Agents › Claude Desktop subagent model, Agents › DeepSeek Harness compaction model") {
			t.Fatalf("%s: %d %s", r[0], code, b)
		}
		var used []provider.Used
		if err := json.Unmarshal([]byte(out.Used), &used); err != nil {
			t.Fatalf("%s: used %q: %v", r[0], out.Used, err)
		}
		named(r[0], used)
	}
	code, b := post("/api/providers/delete", `{"ids":["a","b"]}`)
	var st providersJSON
	if err := json.Unmarshal(b, &st); err != nil || code != 200 || len(st.Unremoved) != 1 || st.Unremoved[0].ID != "a" {
		t.Fatalf("several: %d, unremoved %+v (%v)", code, st.Unremoved, err)
	}
	named("several", st.Unremoved[0].Used)
	var left []string
	for _, p := range provider.All() {
		left = append(left, p.ID)
	}
	if slices.Sort(left); !slices.Equal(left, []string{"a", "c"}) {
		t.Errorf("left %v", left)
	}
}
