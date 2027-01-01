package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// searchingRelay is a fake relay of OpenAI's API that answers Codex's
// web.run at /v1/alpha/search and a turn at /v1/responses, and records
// what reached it.
type searchingRelay struct {
	*httptest.Server
	mu     sync.Mutex
	paths  []string
	bodies []map[string]any
	heads  []http.Header
	status int
}

func newSearchingRelay(t *testing.T) *searchingRelay {
	t.Helper()
	f := &searchingRelay{status: 200}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var q map[string]any
		json.Unmarshal(b, &q)
		f.mu.Lock()
		f.paths = append(f.paths, r.URL.Path)
		f.bodies = append(f.bodies, q)
		f.heads = append(f.heads, r.Header.Clone())
		status := f.status
		f.mu.Unlock()
		switch r.URL.Path {
		case "/v1/alpha/search":
			if status != 200 {
				w.Header().Set("Retry-After", "9")
				w.Header().Set("X-Request-Id", "search-17")
				w.Header().Set("X-Private", "hidden")
				http.Error(w, `{"error":"no search here"}`, status)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"encrypted_output":"relay-cipher","output":"OpenAI news from the relay","results":[{"type":"text_result","ref_id":"turn0search0","url":"https://example.com/r"}]}`)
		case "/v1/responses":
			if q["stream"] == true {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"object\":\"response\",\"status\":\"in_progress\",\"model\":\"gpt-5.5\",\"output\":[]}}\n\n"+
					"event: response.output_item.done\ndata: {\"type\":\"response.output_item.done\",\"output_index\":0,\"item\":{\"type\":\"message\",\"id\":\"msg_1\",\"role\":\"assistant\",\"status\":\"completed\",\"content\":[{\"type\":\"output_text\",\"text\":\"Go 1.27.1 is out.\",\"annotations\":[]}]}}\n\n"+
					"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"object\":\"response\",\"status\":\"completed\",\"model\":\"gpt-5.5\",\"output\":[{\"type\":\"message\",\"id\":\"msg_1\",\"role\":\"assistant\",\"status\":\"completed\",\"content\":[{\"type\":\"output_text\",\"text\":\"Go 1.27.1 is out.\",\"annotations\":[]}]}],\"usage\":{\"input_tokens\":5,\"output_tokens\":5,\"total_tokens\":10}}}\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"resp_1","object":"response","status":"completed","model":"gpt-5.5","output":[{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","query":"go"}},{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Go 1.27.1 is out.","annotations":[]}]}],"usage":{"input_tokens":5,"output_tokens":5,"total_tokens":10}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *searchingRelay) reached() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

func (f *searchingRelay) reset(status int) {
	f.mu.Lock()
	f.paths, f.bodies, f.heads, f.status = nil, nil, nil, status
	f.mu.Unlock()
}

func TestCodexWebRunGoesToRelayThatSearches(t *testing.T) {
	fresh(t)
	relay := newSearchingRelay(t)
	save := func(searches bool) {
		t.Helper()
		p := provider.Provider{ID: "relay", Name: "Relay", Key: "relay-k", Responses: relay.URL + "/v1", Models: []string{"gpt-5.5"}, Searches: searches}
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	h := New().Handler()

	save(false)
	if w := codexSearchPost(h, "/v1/alpha/search", codexSearchBody("relay/gpt-5.5")); w.Code != 502 || len(relay.reached()) != 0 {
		t.Fatalf("off: %d %v", w.Code, relay.reached())
	}

	// on: the relay's own search, the request as it came, its answer as it is
	save(true)
	for _, path := range []string{"/v1/alpha/search", CodexPath + "/alpha/search"} {
		relay.reset(200)
		got := readSearchReply(t, codexSearchPost(h, path, codexSearchBody("relay/gpt-5.5")))
		if got.Output != "OpenAI news from the relay" || got.EncryptedOutput == nil || *got.EncryptedOutput != "relay-cipher" || len(got.Results) != 1 {
			t.Fatalf("%s: answered %+v", path, got)
		}
		if p := relay.reached(); len(p) != 1 || p[0] != "/v1/alpha/search" {
			t.Fatalf("%s: relay reached %v", path, p)
		}
		q, hd := relay.bodies[0], relay.heads[0]
		cmds, _ := q["commands"].(map[string]any)
		if q["model"] != "gpt-5.5" || q["id"] != "search-session" || cmds["open"] == nil || cmds["search_query"] == nil || q["settings"] == nil || q["max_output_tokens"] != float64(2500) {
			t.Fatalf("%s: body %v", path, q)
		}
		if hd.Get("Authorization") != "Bearer relay-k" || hd.Get("x-openai-actor-authorization") != "" ||
			hd.Get("x-codex-turn-metadata") != `{"turn_id":"t1"}` || hd.Get("originator") != "codex_exec" {
			t.Fatalf("%s: headers %v", path, hd)
		}
	}

	relay.reset(404)
	if w := codexSearchPost(h, "/v1/alpha/search", codexSearchBody("relay/gpt-5.5")); w.Code != 404 || w.Body.String() != `{"error":"no search here"}`+"\n" || len(relay.reached()) != 1 {
		t.Fatalf("failed relay: %d %s", w.Code, w.Body)
	}
}

func TestCodexWebRunHonorsModelPicks(t *testing.T) {
	fresh(t)
	relay := newSearchingRelay(t)
	base := relay.URL + "/v1"
	if err := catalog.SaveLive("relay", base, []catalog.Model{{ID: "public"}, {ID: "private"}}); err != nil {
		t.Fatal(err)
	}
	p := provider.Provider{ID: "relay", Name: "Relay", Key: "k", Responses: base, Models: []string{"public"}, Searches: true}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	for _, path := range []string{"/v1/alpha/search", CodexPath + "/alpha/search"} {
		w := codexSearchPost(h, path, codexSearchBody("relay/private"))
		if w.Code != http.StatusForbidden || len(relay.reached()) != 0 {
			t.Errorf("%s: unticked model answered %d, upstream %v", path, w.Code, relay.reached())
		}
	}
	if err := provider.SetModels("relay", []string{"public", "private"}); err != nil {
		t.Fatal(err)
	}
	w := codexSearchPost(h, "/v1/alpha/search", codexSearchBody("relay/private"))
	if w.Code != http.StatusOK || len(relay.reached()) != 1 {
		t.Fatalf("ticked model answered %d, upstream %v", w.Code, relay.reached())
	}
}

func TestCodexWebRunPassesRelayRefusalForBothKeys(t *testing.T) {
	fresh(t)
	first, next := newSearchingRelay(t), newSearchingRelay(t)
	first.reset(http.StatusTooManyRequests)
	for _, p := range []provider.Provider{
		{ID: "first", Name: "First", Key: "a", Responses: first.URL + "/v1", Models: []string{"m"}, Searches: true, Fallback: []string{"next/m"}},
		{ID: "next", Name: "Next", Key: "b", Responses: next.URL + "/v1", Models: []string{"m"}, Searches: true},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	keys, secrets := newCaller(t, "First only", "Both")
	if _, err := access.Update("models-key", access.Change{Key: keys[0].ID, Models: []string{"first/m"}}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	for i, secret := range secrets {
		w := keyDo(h, secret, "POST", "/v1/alpha/search", codexSearchBody("first/m"))
		if w.Code != 429 || w.Body.String() != `{"error":"no search here"}`+"\n" || w.Header().Get("Retry-After") != "9" || w.Header().Get("X-Request-Id") != "search-17" || w.Header().Get("X-Private") != "" || len(first.reached()) != i+1 || len(next.reached()) != 0 {
			t.Fatalf("key %d: %d %q headers %v first %v next %v", i, w.Code, w.Body.String(), w.Header(), first.reached(), next.reached())
		}
	}
}

func TestCodexWebRunInGroupFollowsLeadingMember(t *testing.T) {
	fresh(t)
	relay := newSearchingRelay(t)
	other := newSearchingRelay(t)
	for _, p := range []provider.Provider{
		{ID: "relay", Name: "Relay", Key: "relay-k", Responses: relay.URL + "/v1", Models: []string{"gpt-5.5"}, Searches: true},
		{ID: "plain", Name: "Plain", Key: "plain-k", Responses: other.URL + "/v1", Models: []string{"gpt-5.5"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	keys, secrets := newCaller(t, "Allowed", "Other")
	h := New().Handler()
	group := func(members ...string) {
		t.Helper()
		if err := provider.RestoreGroups([]provider.Group{{
			ID: "g", Members: members, Routing: provider.Ordered, Keys: []string{keys[0].ID},
		}}); err != nil {
			t.Fatal(err)
		}
	}

	group("relay/gpt-5.5", "plain/gpt-5.5")
	search := func(secret string) *httptest.ResponseRecorder {
		return keyDo(h, secret, "POST", "/v1/alpha/search", codexSearchBody("group/g"))
	}
	if w := search(secrets[1]); w.Code != 403 || len(relay.reached()) != 0 || len(other.reached()) != 0 {
		t.Errorf("key outside the group: %d, reached %v %v", w.Code, relay.reached(), other.reached())
	}
	if w := search(secrets[0]); w.Code != 200 || len(relay.reached()) != 1 {
		t.Fatalf("bound key: %d, relay %v", w.Code, relay.reached())
	}
	relay.reset(200)
	got := readSearchReply(t, codexSearchPost(h, "/v1/alpha/search", codexSearchBody("group/g")))
	if got.Output != "OpenAI news from the relay" || len(other.reached()) != 0 {
		t.Fatalf("relay first: %+v, plain %v", got, other.reached())
	}
	if relay.bodies[0]["model"] != "gpt-5.5" {
		t.Fatalf("relay asked for %v", relay.bodies[0]["model"])
	}

	relay.reset(200)
	group("plain/gpt-5.5", "relay/gpt-5.5")
	if w := codexSearchPost(h, "/v1/alpha/search", codexSearchBody("group/g")); w.Code != 502 || len(relay.reached()) != 0 || len(other.reached()) != 0 {
		t.Fatalf("plain first: %d %v %v", w.Code, relay.reached(), other.reached())
	}
}

func TestResponsesWebSearchToolToRelayThatSearches(t *testing.T) {
	fresh(t)
	relay := newSearchingRelay(t)
	body := `{"model":"relay/gpt-5.5","stream":false,"input":[{"role":"user","content":[{"type":"input_text","text":"What is the latest Go release?"}]}],"tools":[{"type":"web_search","external_web_access":true}]}`
	ask := func(searches bool) map[string]any {
		t.Helper()
		if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "relay-k", Responses: relay.URL + "/v1", Models: []string{"gpt-5.5"}, Searches: searches}); err != nil {
			t.Fatal(err)
		}
		relay.reset(200)
		rec := httptest.NewRecorder()
		New().Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body)))
		if rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if len(relay.bodies) == 0 {
			t.Fatal("the relay was asked nothing")
		}
		return relay.bodies[0]
	}
	hasSearch := func(q map[string]any) bool {
		tools, _ := q["tools"].([]any)
		for _, x := range tools {
			if m, _ := x.(map[string]any); m["type"] == "web_search" {
				return true
			}
		}
		return false
	}
	if q := ask(true); !hasSearch(q) {
		t.Fatalf("on: tools %v", q["tools"])
	}
	if q := ask(false); hasSearch(q) {
		t.Fatalf("off: the relay was sent web_search: %v", q["tools"])
	}
}
