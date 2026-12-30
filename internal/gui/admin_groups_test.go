package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// adminGroupsHome is a sandbox with two providers that both serve m1, so
// magpie finds the group auto-m1 (#6307).
func adminGroupsHome(t *testing.T) {
	t.Helper()
	sandboxHome(t)
	for _, p := range []provider.Provider{
		{ID: "a", Name: "A", Key: "sk-a-canary-0123456789", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1", "m2"}},
		{ID: "b", Name: "B", Key: "sk-b-0123456789", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1", "m3"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
}

func storedGroup(id string) provider.Group {
	g, _ := adminGroup(id)
	return g.Group
}

func adminGroupsOf(t *testing.T, w *httptest.ResponseRecorder) groupsJSON {
	t.Helper()
	var out groupsJSON
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return out
}

// #6307 (ljayic on X): the groups magpie finds are listed and set through
// the API, with the page's own checks: what it refuses, the API refuses.
func TestAdminAPIRoutingGroups(t *testing.T) {
	adminGroupsHome(t)
	w := adminDo(t, "GET", "/routing-groups", "")
	if got := adminGroupsOf(t, w); len(got.Groups) != 1 || got.Groups[0].ID != "auto-m1" || !got.Groups[0].Disabled {
		t.Fatalf("list: %+v, want the found auto-m1, off", got.Groups)
	}
	if strings.Contains(w.Body.String(), "sk-a-canary") {
		t.Fatal("the answer tells a provider's key")
	}
	adminGroupsOf(t, adminDo(t, "POST", "/routing-groups/save", `{"id":"auto-m1","members":["b/m1"],"routing":"rotate","on":true}`))
	// by its id and by the ref agents pick it by
	for _, id := range []string{"auto-m1", "auto/m1"} {
		w := adminDo(t, "GET", "/routing-groups/"+id, "")
		var g groupJSON
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &g) != nil {
			t.Fatalf("get %s: %d %s", id, w.Code, w.Body)
		}
		if g.ID != "auto-m1" || g.Disabled || g.Routing != "rotate" || !slices.Equal(g.Off, []string{"a/m1"}) {
			t.Errorf("get %s after the save: %+v", id, g.Group)
		}
	}
	// a save keeps what it doesn't send
	adminGroupsOf(t, adminDo(t, "POST", "/routing-groups/save", `{"id":"auto-m1","on":false}`))
	if g := storedGroup("auto-m1"); !g.Disabled || g.Routing != "rotate" || !slices.Equal(g.Off, []string{"a/m1"}) {
		t.Errorf("switched off: %+v", g)
	}
	before := storedGroup("auto-m1")
	for _, body := range []string{
		`{"id":"nope","on":true}`,
		`{"id":"auto-m1","members":["a/m2"]}`,
		`{"id":"auto-m1","members":[],"on":true}`,
		`{"id":"auto-m1","routing":"fastest"}`,
		`{"id":"auto-m1","name":"Team"}`,
	} {
		if w := adminDo(t, "POST", "/routing-groups/save", body); w.Code != http.StatusBadRequest {
			t.Errorf("save %s: %d %s, want 400", body, w.Code, w.Body)
		}
	}
	if g := storedGroup("auto-m1"); !reflect.DeepEqual(g, before) {
		t.Errorf("a refused save changed the group: %+v, was %+v", g, before)
	}
	if w := adminDo(t, "GET", "/routing-groups/nope", ""); w.Code != 404 {
		t.Errorf("get nope: %d, want 404", w.Code)
	}
	// magpie finds the groups: none is made, renamed or removed
	for _, a := range []string{"create", "update", "delete", "copy", "switch", "found", "nope"} {
		if w := adminDo(t, "POST", "/routing-groups/"+a, `{"id":"auto-m1"}`); w.Code != 404 {
			t.Errorf("%s: %d, want 404", a, w.Code)
		}
	}
}

// The routing groups are behind the management API's guard like every
// route under it, as the gateway's own listener serves them: no key,
// a key that may not manage magpie, a key allowed from this computer
// only from another, and a browser, are refused; and nothing is changed.
func TestAdminAPIRoutingGroupsGuarded(t *testing.T) {
	adminGroupsHome(t)
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	t.Setenv("MAGPIE_TRUST_PROXY", "")
	s := settings.Load()
	t.Cleanup(gateway.ServeSharing())
	s.LAN = true
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	secret := map[string]string{}
	for _, name := range []string{"plain", "local", "any"} {
		k, err := access.Update("add-key", access.Change{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		secret[name] = k
	}
	keys, _ := access.List()
	for _, k := range keys {
		if k.Name == "local" || k.Name == "any" {
			if _, err := access.Update("admin-key", access.Change{Key: k.ID, Admin: k.Name}); err != nil {
				t.Fatal(err)
			}
		}
	}
	h := gateway.New().Front()
	const loop, lan = "127.0.0.1:50000", "192.0.2.7:50000"
	call := func(method, path, from, key, body string, hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, gateway.AdminPath+path, strings.NewReader(body))
		r.RemoteAddr, r.Host = from, "127.0.0.1:3425"
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const save = `{"id":"auto-m1","on":true}`
	for _, c := range []struct {
		name, from, key string
		hdr             map[string]string
		want            int
	}{
		{"no key", loop, "", nil, 401},
		{"no key from the network", lan, "", nil, 401},
		{"a key that may not manage", loop, secret["plain"], nil, 403},
		{"a key that may not manage, from the network", lan, secret["plain"], nil, 403},
		{"a local key from the network", lan, secret["local"], nil, 403},
		{"a local key through a proxy", loop, secret["local"], map[string]string{"X-Forwarded-For": "203.0.113.9"}, 403},
		{"a browser with the key", loop, secret["local"], map[string]string{"Origin": "http://127.0.0.1:3425"}, 403},
	} {
		for _, rq := range []struct{ method, path, body string }{
			{"GET", "routing-groups", ""},
			{"GET", "routing-groups/auto-m1", ""},
			{"POST", "routing-groups/save", save},
		} {
			if w := call(rq.method, rq.path, c.from, c.key, rq.body, c.hdr); w.Code != c.want {
				t.Errorf("%s: %s %s: %d %s, want %d", c.name, rq.method, rq.path, w.Code, w.Body, c.want)
			}
		}
	}
	if !storedGroup("auto-m1").Disabled {
		t.Fatal("a refused call switched the group on")
	}
	if w := call("POST", "routing-groups/save", loop, secret["local"], save, nil); w.Code != 200 || storedGroup("auto-m1").Disabled {
		t.Fatalf("a local key from this computer: %d %s", w.Code, w.Body)
	}
	if w := call("GET", "routing-groups/auto-m1", lan, secret["any"], "", nil); w.Code != 200 {
		t.Fatalf("an any key from the network: %d %s", w.Code, w.Body)
	}
	if w := call("POST", "routing-groups/save", lan, secret["any"], `{"id":"auto-m1","on":false}`, nil); w.Code != 200 || !storedGroup("auto-m1").Disabled {
		t.Fatalf("an any key from the network switches it off: %d %s", w.Code, w.Body)
	}
}
