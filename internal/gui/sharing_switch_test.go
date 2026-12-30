package gui

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/gwbudget"
	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/settings"
)

func TestSharingSwitch(t *testing.T) {
	h := builtinHome(t)
	t.Setenv("MAGPIE_ADDR", "0.0.0.0:36420")
	if _, err := pluginrt.Settle(); err != nil {
		t.Fatal(err)
	}
	if err := pluginrt.SetPreset(pluginrt.PresetAll); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	check := func(on bool) {
		t.Helper()
		builtinsState()
		if settings.Load().LAN != on || gateway.OnNetwork() != on {
			t.Errorf("sharing=%t, LAN=%t network=%t", on, settings.Load().LAN, gateway.OnNetwork())
		}
		page := request("GET", "/", "").Body.String()
		if !strings.Contains(page, "localgateway.js") || !strings.Contains(page, "routing/client.js") || strings.Contains(page, "plugins/gateway/client.js") != on {
			t.Errorf("sharing=%v, wrong scripts", on)
		}
		if got := request("GET", "/api/caller-keys", "").Code; (on && got != 200) || (!on && got != 404) {
			t.Errorf("sharing=%t keys=%d", on, got)
		}
		if !on {
			for _, path := range []string{"/api/settings/lan", "/api/settings/tunnels", "/api/caller-keys/add-key"} {
				if got := request("POST", path, `{"on":true,"name":"disabled"}`).Code; got != 404 {
					t.Errorf("disabled %s returned %d", path, got)
				}
			}
		}
	}
	toggle := func(on bool) {
		t.Helper()
		body := `{"id":"gateway","on":false}`
		if on {
			body = `{"id":"gateway","on":true}`
		}
		if w := postBuiltin(h, body); w.Code != 200 {
			t.Fatalf("%s: %s", body, w.Body)
		}
	}
	check(false)
	if w := request("POST", "/api/settings/localkey", `{"on":true}`); w.Code != 200 || !gateway.KeyHere() {
		t.Fatal("local authentication unavailable")
	}
	check(false)
	if keys, err := access.List(); err != nil || len(keys) != 0 {
		t.Fatal("local authentication created a managed key without a browser extension", err)
	}
	toggle(true)
	check(true)
	if _, err := access.Update("add-key", access.Change{Name: "Test"}); err != nil {
		t.Fatal(err)
	}
	keys, err := access.List()
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, k := range keys {
		if k.Name == "Test" {
			id = k.ID
		}
	}
	if id == "" {
		t.Fatal("missing shared key")
	}
	if _, err = access.Update("limit-key", access.Change{Key: id, Limit: &access.Limit{Tokens: 120, Period: "day"}}); err != nil {
		t.Fatal(err)
	}
	who := access.Identity{KeyID: id, Limit: &access.Limit{Tokens: 120, Period: "day"}}
	if l, err := gwbudget.Limiting(who); err != nil || l == nil {
		t.Fatalf("no limiter: %v", err)
	}
	if w := postBuiltin(h, `{"id":"gateway","on":false}`); w.Code != 400 || !strings.Contains(w.Body.String(), "in use") {
		t.Fatalf("disabled sharing with an existing key: %d", w.Code)
	}
	check(true)
	if err := access.ConfigureLAN(false, false); err != nil {
		t.Fatal(err)
	}
	builtinsState()
	if gateway.OnNetwork() || !gateway.SharingActive() || request("GET", "/api/caller-keys", "").Code != 200 {
		t.Fatal("local management must stay available without sharing the listener")
	}
	if l, err := gwbudget.Limiting(who); err != nil || l == nil {
		t.Fatal("local managed key lost its limits")
	}
	if err := access.ConfigureLAN(true, false); err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if _, err := access.Update("remove-key", access.Change{Key: k.ID}); err != nil {
			t.Fatal(err)
		}
	}
	toggle(false)
	check(false)
	if !gateway.KeyHere() {
		t.Fatal("sharing changed local auth")
	}
	if _, err := gwbudget.Limiting(who); err == nil {
		t.Fatal("limiter still active")
	}
}
