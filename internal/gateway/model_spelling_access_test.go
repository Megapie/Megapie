package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// renamedOff is a relay whose model big-1 the user lists as "cheap" and
// whose list is what the vendor's endpoint gave. picks are the models
// ticked, by the vendor's ids, none for every one.
func renamedOff(t *testing.T, picks ...string) *keyed {
	t.Helper()
	fresh(t)
	v := &keyed{}
	up := httptest.NewServer(v)
	t.Cleanup(up.Close)
	var ms []catalog.Model
	for _, id := range []string{"big-1", "big-1@500k", "small-1"} {
		ms = append(ms, catalog.Model{ID: id, Context: 128000})
	}
	if err := catalog.SaveLive("relay", up.URL+"/v1", ms); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Models: picks, Chat: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := provider.SetModelID("relay/big-1", "cheap"); err != nil {
		t.Fatal(err)
	}
	return v
}

// everyTalk are the routes that hold a conversation, asked for model.
func everyTalk(model string) []struct{ name, path, body string } {
	return []struct{ name, path, body string }{
		{"chat", "/v1/chat/completions", `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`},
		{"messages", "/v1/messages", `{"model":"` + model + `","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`},
		{"responses", "/v1/responses", `{"model":"` + model + `","input":"hi"}`},
		{"count_tokens", "/v1/messages/count_tokens", `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`},
		{"gemini", "/v1beta/models/" + model + ":generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	}
}

// Unticked in the provider's list, a model listed by the user's id isn't
// sent there by the vendor's id either; ticked, it is.
func TestUntickedRenamedModelNotServedByItsOwnID(t *testing.T) {
	v := renamedOff(t, "small-1")
	for _, model := range []string{"relay/cheap", "relay/big-1", "relay/BIG-1"} {
		for _, c := range everyTalk(model) {
			code, body := askAt(t, c.path, c.body)
			if code != 403 || !strings.Contains(body, "ticked") || len(v.tried) != 0 {
				t.Errorf("%s as %s: %d %.200s, tried %v", c.name, model, code, body, v.tried)
			}
			v.tried = nil
		}
	}
	if err := provider.SetModels("relay", []string{"small-1", "cheap"}); err != nil {
		t.Fatal(err)
	}
	if code, body := askAt(t, "/v1/chat/completions", everyTalk("relay/big-1")[0].body); code != 200 {
		t.Errorf("ticked: %d %s", code, body)
	}
}

// thinkers is a relay that lists one model by an id for each level, which
// magpie lists as one (gemini-4-argon), and a second whose levels the user
// set, listed as "quick".
func thinkers(t *testing.T, picks ...string) *keyed {
	t.Helper()
	fresh(t)
	v := &keyed{}
	up := httptest.NewServer(v)
	t.Cleanup(up.Close)
	var ms []catalog.Model
	for _, id := range []string{"gemini-4-argon-high", "gemini-4-argon-low", "gemini-4-argon-medium", "glm-5", "small-1"} {
		ms = append(ms, catalog.Model{ID: id, Context: 128000})
	}
	if err := catalog.SaveLive("relay", up.URL+"/v1", ms); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Models: picks, Chat: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetModelEfforts("relay/glm-5", []string{"low", "medium", "high"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := provider.SetModelID("relay/glm-5", "quick"); err != nil {
		t.Fatal(err)
	}
	return v
}

// listAs has the user's settings list own, a provider's model, by ref.
func listAs(t *testing.T, ref, own string) {
	t.Helper()
	st := settings.Load()
	if st.ModelIDs == nil {
		st.ModelIDs = map[string]string{}
	}
	st.ModelIDs[ref] = own
	if err := settings.Save(st); err != nil {
		t.Fatal(err)
	}
}

// A gateway key held to a range of thinking levels is held to it by the ids
// that say a level, whoever's spelling they are: the vendor's own id of a
// model the user lists by another, and any case a relay may ignore.
func TestKeyLevelsHoldEverySpellingOfALevelID(t *testing.T) {
	fresh(t)
	v := newLevelVendor(t)
	var ms []catalog.Model
	for _, id := range []string{"gemini-4-argon-high", "gemini-4-argon-low", "gemini-4-argon-medium", "glm-5"} {
		ms = append(ms, catalog.Model{ID: id})
	}
	if err := catalog.SaveLive("rl", v.URL+"/v1", ms); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "rl", Name: "Relay", Key: "k", Chat: v.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetModelEfforts("rl/glm-5", []string{"low", "medium", "high"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := provider.SetModelID("rl/glm-5", "quick"); err != nil {
		t.Fatal(err)
	}
	keys, secrets := newCaller(t, "Held")
	holdLevels(t, keys[0].ID, "", "low")
	h := New().Handler()
	for _, model := range []string{"rl/gemini-4-argon-high", "rl/Gemini-4-Argon-HIGH", "rl/quick-high", "rl/glm-5-high", "rl/GLM-5-high",
		"rl/models/gemini-4-argon-high", "rl/gemini-4-argon-high:latest", "rl//gemini-4-argon-high", "rl/models/glm-5-high", "rl/quick-high:latest"} {
		if w := keyDo(h, secrets[0], "POST", "/v1/chat/completions", levelBody(levelClients[0].bare, model, "")); w.Code != 200 {
			t.Fatalf("%s: %d %s", model, w.Code, w.Body)
		}
		ask := v.one(t)
		if sent := gjson.Get(ask.body, "model").String(); strings.HasSuffix(strings.ToLower(sent), "-high") || !strings.HasSuffix(sent, "-low") && gjson.Get(ask.body, "reasoning_effort").String() != "low" {
			t.Errorf("%s with a key held to low went as %s", model, ask.body)
		}
	}
}

// otherwise are the ways to write a relay's model id that name the same
// model to one vendor or another: Google's models/, Ollama's :latest, and a
// slash more, which a server cleans away.
func otherwise(id string) []string {
	return []string{"models/" + id, "MODELS/" + id, "/" + id, id + "/", id + ":latest", id + ":LATEST", "models/models/" + id, "models//" + id + ":latest"}
}

// askOf is askAt of one gateway.
func askOf(s *Server, path, body string) (int, string) {
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
	return rec.Code, rec.Body.String()
}
