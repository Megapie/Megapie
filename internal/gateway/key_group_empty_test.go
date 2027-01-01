package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// aiandcloud on X: a gateway key held to a routing group whose providers
// are all gone, off or removed was told every provider and model magpie
// has. A request for the group (or any model it couldn't resolve) went
// to unknownModel, which listed every id and the nearest ones from the
// whole catalog before the key was looked at. What a key held to some
// models is told, on every route, is only what it may use: with nothing
// left in its group, nothing.
func TestKeyGroupWithNothingLeaksNothing(t *testing.T) {
	fresh(t)
	plan := &fake{t: t, ctype: "application/json", reply: `{}`}
	spare := &fake{t: t, ctype: "application/json", reply: `{}`}
	twoProviders(t, plan, spare)
	for _, p := range []provider.Provider{
		{ID: "hidden", Name: "Hidden Vendor", Chat: "https://hidden.invalid/v1", Key: "k-hidden", Models: []string{"secret-model", "embedding-secret", "m1", "g", "o", "shut", "veiled-a"}},
		{ID: "offvendor", Name: "Off Vendor", Chat: "https://off.invalid/v1", Key: "k-off", Models: []string{"offmodel", "o"}},
		{ID: "veiled", Name: "Veiled Vendor", Chat: "https://veiled.invalid/v1", Key: "k-veiled", Models: []string{"veiled-a", "shut", "secret-model"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	serveOn(t, "removed", "gone-key", []string{"g"}, spare)
	orderedTestGroup(t, "g", "removed/g")
	orderedTestGroup(t, "o", "offvendor/o")
	orderedTestGroup(t, "m1", "hidden/m1", "plan/m1")
	orderedTestGroup(t, "veiled-a", "veiled/veiled-a")
	orderedTestGroup(t, "secret-model", "hidden/secret-model")
	off := false
	if err := provider.ConfigureGroup(provider.AutoGroupID("shut"), []string{"hidden/shut"}, nil, &off); err != nil {
		t.Fatal(err)
	}
	if err := provider.Delete("removed"); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetOff("offvendor", true); err != nil {
		t.Fatal(err)
	}
	keys, secrets := newCaller(t, "Held to g", "Held to o", "Held to plan")
	for i, models := range [][]string{{"group/auto-g"}, {"group/auto-o"}, {"plan/*"}} {
		if _, err := access.Update("models-key", access.Change{Key: keys[i].ID, Models: models}); err != nil {
			t.Fatal(err)
		}
	}
	// what a key not given them must never read
	secretsOf := func(key int) []string {
		out := []string{"hidden", "Hidden Vendor", "secret-model", "embedding-secret", "private", "Private Group", "offvendor", "Off Vendor", "offmodel", "spare/m2", "veiled", "Veiled Vendor", "Shut Group"}
		if key != 2 {
			out = append(out, "plan/m1")
		}
		return out
	}
	h := New().Handler()
	do := func(secret, method, path, body string) (int, string) {
		t.Helper()
		var r *http.Request
		if body != "" {
			r = httptest.NewRequest(method, path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
		} else {
			r = httptest.NewRequest(method, path, nil)
		}
		r.Header.Set("Authorization", "Bearer "+secret)
		r.Header.Set("x-api-key", secret)
		r.Header.Set("anthropic-version", "2023-06-01")
		r.RemoteAddr = "192.168.1.20:5555" // another computer on the LAN
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	type req struct{ method, path, body string }
	asking := func(model string) []req {
		return []req{
			{"POST", "/v1/chat/completions", `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`},
			{"POST", "/v1/responses", `{"model":"` + model + `","input":"hi"}`},
			{"POST", "/v1/messages", `{"model":"` + model + `","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`},
			{"POST", "/v1/messages/count_tokens", `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`},
			{"POST", "/v1beta/models/" + model + ":generateContent", `{"contents":[{"parts":[{"text":"hi"}]}]}`},
			{"POST", "/v1beta/models/" + model + ":countTokens", `{"contents":[{"parts":[{"text":"hi"}]}]}`},
			{"POST", "/v1/embeddings", `{"model":"` + model + `","input":"hi"}`},
			{"POST", "/api/chat", `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}],"stream":false}`},
			{"GET", "/v1/models/" + model, ""},
			{"POST", "/v1/images/generations", `{"model":"` + model + `","prompt":"a cat"}`},
			{"GET", "/v1/realtime?model=" + model, ""},
			{"POST", "/v1/realtime/sd", `{"session":{"model":"` + model + `"}}`},
		}
	}
	lists := []req{
		{"GET", "/v1/models", ""},
		{"GET", "/v1/models?format=text", ""},
		{"GET", "/v1/models?kind=all", ""},
		{"GET", "/v1/models?format=" + OpenCodeFormat, ""},
		{"GET", "/v1/models?format=" + AntigravityFormat, ""},
		{"GET", "/v1beta/models", ""},
		{"GET", "/models", ""},
		{"GET", "/api/tags", ""},
		{"GET", CodexCatalogPath, ""},
		{"GET", "/v1/magpie/quotas?kept=1", ""},
	}
	for key, secret := range secrets {
		var rs []req
		rs = append(rs, lists...)
		// the key's own group, one it wasn't given, a model of a
		// provider switched off, one magpie knows nothing of, words near
		// the hidden ones
		for _, m := range []string{"group/auto-g", "group/auto-o", "auto/g", "auto/o", "group/auto-m1", "auto/veiled-a", "auto/shut", "group/g", "group/o", "g", "group/private", "hidden/secret-model", "offvendor/offmodel", "secret-model", "secret", "nothing-at-all", "auto/secret-model", "group/shut", "group/allveiled", "veiled-a"} {
			rs = append(rs, asking(m)...)
		}
		for _, q := range rs {
			code, body := do(secret, q.method, q.path, q.body)
			// a count magpie can't make anywhere is its local estimate,
			// which tells nothing
			if code == http.StatusOK && q.body != "" && !strings.Contains(strings.ToLower(q.path), "count") {
				t.Errorf("key %d: %s %s %s served: %s", key, q.method, q.path, q.body, body)
			}
			// the model asked for is said back as asked
			asked := ""
			if i := strings.Index(q.body, `"model":"`); i >= 0 {
				asked = q.body[i+9:]
				asked = asked[:strings.Index(asked, `"`)]
			} else if rest, ok := strings.CutPrefix(q.path, "/v1beta/models/"); ok {
				asked, _, _ = strings.Cut(rest, ":")
			} else if rest, ok := strings.CutPrefix(q.path, "/v1/models/"); ok {
				asked = rest
			} else if rest, ok := strings.CutPrefix(q.path, "/v1/realtime?model="); ok {
				asked = rest
			}
			// as asked, or in its own spelling (auto/x is group/auto-x)
			said := body
			if asked != "" {
				said = strings.ReplaceAll(said, provider.CanonicalRef(asked), "")
				said = strings.ReplaceAll(said, asked, "")
			}
			for _, s := range secretsOf(key) {
				if strings.Contains(said, s) {
					t.Errorf("key %d: %s %s %s told it %q: %d %s", key, q.method, q.path, q.body, s, code, body)
					break
				}
			}
		}
	}
}
