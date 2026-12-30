package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

// asked is what a vendor was asked for, in order, from the several
// goroutines a model test runs at once.
type asked struct {
	mu     sync.Mutex
	models []string
}

// record takes the model from a fake vendor's request and records it only
// when the request carries this test's key. Other local clients can reach
// the fake's port (#6535). A request with the key and no model still counts.
func (a *asked) record(r *http.Request, key string) string {
	if !sentByTest(r.Header, key) {
		return ""
	}
	var b struct {
		Model string `json:"model"`
	}
	json.NewDecoder(r.Body).Decode(&b)
	a.mu.Lock()
	a.models = append(a.models, b.Model)
	a.mu.Unlock()
	return b.Model
}

func (a *asked) all() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.models)
}

// wire takes what the vendor was asked for since the last call and says
// whether every one of those requests named a model the way a turn does:
// by the name on the wire, and nothing else. Taking it empties the record,
// so a probe that went out under the name magpie knows can't be vouched
// for by a later probe that went out under the right one.
func (a *asked) wire(t *testing.T, what string, want []string) []string {
	t.Helper()
	a.mu.Lock()
	got := slices.Clone(a.models)
	a.models = nil
	a.mu.Unlock()
	if len(got) == 0 {
		t.Errorf("%s asked the vendor for no model at all", what)
	}
	for _, m := range got {
		if !slices.Contains(want, m) {
			t.Errorf("%s asked the vendor for %q; a turn only ever carries %v", what, m, want)
		}
	}
	return got
}

// asking is a vendor that answers with the model it was asked for, as a
// relay does when it serves models under ids of its own, and records what it
// was asked for.
func asking(t *testing.T, a *asked) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"data":[{"id":"model-2"},{"id":"model-3"}]}`)
			return
		}
		model := a.record(r, t.Name())
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"id":"x","model":`+strconv.Quote(model)+
			`,"choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":5,"completion_tokens":3}}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(s.Close)
	return s
}

// nameUpstream lists the provider's own model as ref, as a user who gave it
// an id of theirs has it (settings' ModelIDs); "" takes that back.
func nameUpstream(t *testing.T, ref, own string) {
	t.Helper()
	s := settings.Load()
	if s.ModelIDs == nil {
		s.ModelIDs = map[string]string{}
	}
	s.ModelIDs[ref] = own
	if own == "" {
		delete(s.ModelIDs, ref)
	}
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
}

// putProvider adds a provider to the file the configured and the signed-in
// ones are merged from, for a provider whose id Save reserves and a test
// still needs magpie to be able to find.
func putProvider(t *testing.T, p map[string]any) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"providers": []map[string]any{p}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(provider.Path()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provider.Path(), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A relay that serves a model under an id of its own is asked for it by that
// id, and by nothing else: the catalog agents see, the routing groups and the
// usage records keep the name magpie knows the model by, so a rename upstream
// is not a rename here.
func TestUpstreamNameReachesTheVendorOnly(t *testing.T) {
	fresh(t)

	var seen asked
	relay, other := asking(t, &seen), asking(t, &seen)

	for _, p := range []provider.Provider{
		{ID: "relay-b", Name: "Relay B", Key: t.Name(), Models: []string{"model-2"}, Chat: relay.URL},
		{ID: "other", Name: "Other", Key: t.Name(), Models: []string{"model-2"}, Chat: other.URL},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	nameUpstream(t, "relay-b/model-2", "vendor-c/model-2-preview")

	s := New()
	ask := func(model string) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(
			`{"model":"`+model+`","max_tokens":1024,"stream":true,`+
				`"messages":[{"role":"user","content":"hi"}]}`))
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s: status %d: %s", model, rec.Code, rec.Body.String())
		}
	}

	// the relay is asked for the model by the name it serves it under
	ask("relay-b/model-2")
	if got := seen.all(); len(got) != 1 || got[0] != "vendor-c/model-2-preview" {
		t.Fatalf("the relay was asked for %v; want the upstream name", got)
	}

	// another provider serving the same model id is left alone: an upstream
	// name is one provider's, not the model's
	ask("other/model-2")
	if got := seen.all(); len(got) != 2 || got[1] != "model-2" {
		t.Fatalf("the other provider was asked for %v", got[1:])
	}

	// the catalog still knows the model by magpie's name for it
	found := false
	for _, e := range provider.Catalog() {
		if e.ID == "relay-b/model-2" {
			found = true
			if e.Model != "model-2" {
				t.Errorf("the catalog shows the model as %q; the canonical name is what agents see", e.Model)
			}
		}
	}
	if !found {
		t.Fatal("relay-b/model-2 is not in the catalog")
	}
	if _, model, ok := provider.Resolve("relay-b/model-2"); !ok || model != "model-2" {
		t.Errorf("Resolve gave %q; the wire name is not the model's identity", model)
	}

	// a call is recorded under the canonical name; what the vendor's own
	// answer said it was is kept beside it, which is what that field is for
	rows := usage.Load(time.Time{})
	if len(rows) == 0 {
		t.Fatal("no call was recorded")
	}
	for _, r := range rows {
		if r.Model != "model-2" {
			t.Errorf("a call was recorded as %q; the vendor's name is not the model's", r.Model)
		}
	}
	if rows[0].Served != "vendor-c/model-2-preview" {
		t.Errorf("the record says the vendor served %q", rows[0].Served)
	}

	// taking the user's name away asks for the model's own again
	nameUpstream(t, "relay-b/model-2", "")
	ask("relay-b/model-2")
	// A local Herdr client can hit a fake vendor's port (#6535).
	resp, err := relay.Client().Get(relay.URL + "/ws/herdr")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := seen.all(); got[len(got)-1] != "model-2" {
		t.Fatalf("after --reset the relay was asked for %q", got[len(got)-1])
	}
}

// The first test drives a request that has to be translated, because the
// relay only speaks Chat Completions. These two cover the paths that test
// cannot reach: a request the provider understands as it came, which magpie
// relays without rebuilding, and the token count asked of the vendor.
func TestUpstreamNameOnNativeAndCountPaths(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
	}{
		{"a request relayed as it came", "/v1/messages"},
		{"a token count asked of the vendor", "/v1/messages/count_tokens"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			var seen asked
			// the vendor's own reply, naming the model it was asked for
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				model := seen.record(r, t.Name())
				w.Header().Set("Content-Type", "application/json")
				if strings.HasSuffix(r.URL.Path, "count_tokens") {
					io.WriteString(w, `{"input_tokens":7}`)
					return
				}
				io.WriteString(w, `{"id":"x","model":`+strconv.Quote(model)+
					`,"content":[{"type":"text","text":"hi"}],`+
					`"usage":{"input_tokens":5,"output_tokens":3}}`)
			}))
			t.Cleanup(up.Close)
			// an Anthropic base, so /v1/messages is the provider's own
			// protocol and the request is relayed rather than rebuilt
			if err := provider.Save(provider.Provider{
				ID: "relay", Name: "Relay", Key: t.Name(),
				Models:    []string{"sol"},
				Anthropic: up.URL,
			}); err != nil {
				t.Fatal(err)
			}
			nameUpstream(t, "relay/sol", "vendor-c/sol-2")

			s := New()
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", tc.path, strings.NewReader(
				`{"model":"relay/sol","max_tokens":64,`+
					`"messages":[{"role":"user","content":"hi"}]}`))
			s.Handler().ServeHTTP(rec, req)
			if rec.Code != 200 {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			if got := seen.all(); len(got) != 1 || got[0] != "vendor-c/sol-2" {
				t.Fatalf("the vendor was asked for %v; want the upstream name", got)
			}
			// "vendor-c/sol-2" is the same model as "sol", and a name that
			// is not a prefix or a dated version of it is exactly what a
			// comparison with magpie's own name would get wrong
			if tc.path == "/v1/messages" {
				if r := lastRoute(s); r.Served != "vendor-c/sol-2" || r.Swapped {
					t.Errorf("the model answered under the relay's own id is marked swapped: %+v", r)
				}
			}
		})
	}
}

// A relay that only knows its own ids would fail a test naming the model
// magpie knows it by, though every real turn reaches it: the provider's own
// tests ask for the model the way a request does. Each of the two probes is
// held to that on its own, on what it asked the relay for while it was the
// only one running — a provider test asking for magpie's name and a model
// test asking for the relay's, read together, both look right.
func TestProviderTestsAskTheWireName(t *testing.T) {
	fresh(t)
	var seen asked
	relay := asking(t, &seen)
	if err := provider.Save(provider.Provider{ID: "relay-b", Name: "Relay B", Key: t.Name(),
		Models: []string{"model-2", "model-3"}, Chat: relay.URL}); err != nil {
		t.Fatal(err)
	}
	nameUpstream(t, "relay-b/model-2", "vendor-c/sol-model-2")
	nameUpstream(t, "relay-b/model-3", "vendor-c/sol-model-3")
	p, err := provider.Find("relay-b")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// the two names the relay serves these models by
	wire := []string{"vendor-c/sol-model-2", "vendor-c/sol-model-3"}

	results := p.Test(ctx)
	if len(results) == 0 {
		t.Fatal("the provider was not tested at all")
	}
	for _, r := range results {
		if !r.OK {
			t.Errorf("the provider's own test failed: %+v", r)
		}
	}
	seen.wire(t, "the provider's own test", wire)

	for _, r := range p.TestModels(ctx, []string{"model-2", "model-3"}) {
		if !r.OK {
			t.Errorf("testing %q failed: %+v", r.Model, r)
		}
	}
	// each model by its own wire name, and both of them asked for
	if got := seen.wire(t, "testing the models", wire); len(got) != len(wire) {
		t.Errorf("testing the models asked the relay for %v; want one request per model", got)
	}
	// the model reported is the one magpie knows, not the relay's own id
	for _, r := range p.TestModels(ctx, []string{"model-2"}) {
		if r.Model != "model-2" {
			t.Errorf("a test reports the model as %q; the canonical id is what the user picked", r.Model)
		}
	}
}

// A drawing is the one request that keeps the name magpie knows the model by:
// the gateway builds those bodies itself, on the images API or on chat with
// modalities, and no upstream name is written into one. A provider test that
// asked for the vendor's own name would be testing a request no turn ever
// makes, and would report a working drawing model as broken.
func TestProviderDrawingTestsAskTheCanonicalName(t *testing.T) {
	fresh(t)
	var seen asked
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		model := seen.record(r, t.Name())
		if strings.HasSuffix(r.URL.Path, "/images/generations") {
			// not served here, so the chat fallback is taken as the
			// gateway takes it
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"id":"x","model":`+strconv.Quote(model)+
			`,"choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":5,"completion_tokens":3}}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(relay.Close)
	if err := provider.Save(provider.Provider{ID: "relay-b", Name: "Relay B", Key: t.Name(),
		Models: []string{"imagine-2"}, Chat: relay.URL}); err != nil {
		t.Fatal(err)
	}
	nameUpstream(t, "relay-b/imagine-2", "vendor-c/imagine-2")
	p, err := provider.Find("relay-b")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range p.TestModels(context.Background(), []string{"imagine-2"}) {
		if !r.OK {
			t.Fatalf("testing the drawing model failed: %+v", r)
		}
	}
	// the images request and the chat one it fell back to, neither carrying
	// the upstream name
	if got := seen.all(); len(got) != 2 || got[0] != "imagine-2" || got[1] != "imagine-2" {
		t.Fatalf("the relay was asked for %v; a drawing goes out under the name MegaPie knows the model by", got)
	}
}

// A turn's route and its ledger row are two views of the one call, so they
// have to judge it against one name: on an Antigravity account the call
// goes out under the variant of the model the effort picks, so a relay that
// answers with that very id has not swapped anything — and one that answers
// with another level's id has, whichever of the two the reader is looking
// at. The route read the model magpie knows where the ledger read the id
// that went out, and told the user two different things about the same
// reply.
//
// The provider here is one of the user's own under an id of its own, which is
// the shape the two views agree on by rule and not by coincidence: a relay's
// id names no account, so neither view reaches for a variant, and both read
// the reply back by the one name that went out. An Antigravity account's
// provider is not a shape a test can build here — it speaks Code Assist,
// which magpie cannot point at a relay — and the rule keyed by the account is
// read in internal/provider, where the account is what a caller hands in.
func TestUpstreamNameReadTheSameByTheRouteAndTheLedger(t *testing.T) {
	fresh(t)
	var raw []catalog.Model
	for _, l := range []string{"gemini-3.7-flash-high - High", "gemini-3.7-flash-low - Low", "gemini-3.7-flash-medium - Medium"} {
		id, name, _ := strings.Cut(l, " - ")
		raw = append(raw, catalog.Model{ID: id, Name: name})
	}
	if err := catalog.SaveLive("antigravity", "", raw); err != nil {
		t.Fatal(err)
	}
	// a relay that answers with an id of its own choosing, the way a vendor
	// serves a model under a name of its own and says which answered
	answers := ""
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Model string `json:"model"`
		}
		json.NewDecoder(r.Body).Decode(&b)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"id":"x","model":`+strconv.Quote(answers)+
			`,"choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":5,"completion_tokens":3}}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(relay.Close)
	putProvider(t, map[string]any{
		"id": "ag-relay", "name": "AG Relay", "key": "k", "chat": relay.URL,
		"models": []string{"gemini-3.7-flash"},
	})
	nameUpstream(t, "ag-relay/gemini-3.7-flash", "vendor-c/gemini-3.7-flash")
	s := New()
	turn := func() (Route, usage.Row) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(
			`{"model":"ag-relay/gemini-3.7-flash","max_tokens":1024,"stream":true,`+
				`"thinking":{"type":"enabled","budget_tokens":24000},`+
				`"messages":[{"role":"user","content":"hi"}]}`))
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		rows, _, _ := usage.Ledger(usage.All, usage.Filter{Query: "gemini-3.7-flash"})
		if len(rows) == 0 {
			t.Fatal("the ledger holds no row for the turn")
		}
		return lastRoute(s), rows[0] // newest first: the turn just made
	}

	// the id the call went out under is the one the wire gave it, so a relay
	// answering with that very id has swapped nothing — in the route and in
	// the ledger alike
	answers = "vendor-c/gemini-3.7-flash"
	route, row := turn()
	if route.Swapped || row.Swapped {
		t.Errorf("the relay answered with the id the call went out under, which is no swap: the route says %v, the ledger %v", route.Swapped, row.Swapped)
	}

	// another model's id is another model, and both views say so
	answers = "vendor-c/gemini-3.7-flash-high"
	route, row = turn()
	if !route.Swapped || !row.Swapped {
		t.Errorf("the relay answered with another level's id: route swapped %v, ledger %v", route.Swapped, row.Swapped)
	}
}

// A relay can have the same id as a subscription. Its own model list
// determines the variant sent.
func TestRouteJudgesTheUpstreamNameByTheAccountAndNotByTheProvidersId(t *testing.T) {
	fresh(t)
	var raw []catalog.Model
	for _, l := range []string{"gemini-3.7-flash-high - High", "gemini-3.7-flash-low - Low", "gemini-3.7-flash-medium - Medium"} {
		id, name, _ := strings.Cut(l, " - ")
		raw = append(raw, catalog.Model{ID: id, Name: name})
	}
	if err := catalog.SaveLive("antigravity", "", raw); err != nil {
		t.Fatal(err)
	}
	answers := ""
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"id":"x","model":`+strconv.Quote(answers)+
			`,"choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":5,"completion_tokens":3}}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(relay.Close)
	putProvider(t, map[string]any{
		"id": "antigravity", "name": "Antigravity", "key": "k", "chat": relay.URL,
		"models": []string{"gemini-3.7-flash"},
	})
	s := New()
	turn := func() Route {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(
			`{"model":"antigravity/gemini-3.7-flash","max_tokens":1024,"stream":true,`+
				`"thinking":{"type":"enabled","budget_tokens":24000},`+
				`"messages":[{"role":"user","content":"hi"}]}`))
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		return lastRoute(s)
	}

	// the relay was asked for the model under its provider's own name, and
	// answered with that id: nothing swapped. A relay of the user's own
	// that lists a model once per effort is asked for the effort's id
	// (effort_variants.go), here the high one, as the turn thinks hard.
	answers = "gemini-3.7-flash-high"
	if r := turn(); r.Swapped {
		t.Errorf("the relay answered with the id it was asked for, which is no swap: the route says %v", r.Swapped)
	}

	// another level of the family is another model, and the route reads it
	// as one
	answers = "gemini-3.7-flash-low"
	if r := turn(); !r.Swapped {
		t.Errorf("the relay answered with a level's id: the route says swapped %v", r.Swapped)
	}
}

// A turn reads the upstream names once, wherever in it they are looked up:
// the id a try goes out under, the body the vendor is sent, the token count
// asked of it. settings.Load reads and parses the whole file every call, so
// a name looked up per place made every turn pay for the settings once per
// place — a turn that named no model at all paying just the same. Reading
// them once also keeps a turn to the names that stood when it came in, so a
// name given while it is on its way is for the turns after it and not for
// the one in the air.
func TestUpstreamNamesAreReadOnceInATurn(t *testing.T) {
	fresh(t)
	var seen []string
	named := false
	// a relay that is given a name for the model it serves while a turn is
	// on its way, and answers with the model it was asked for, as a relay
	// serving a model under an id of its own does
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Model string `json:"model"`
		}
		json.NewDecoder(r.Body).Decode(&b)
		seen = append(seen, b.Model)
		if !named {
			named = true
			st := settings.Load()
			st.ModelIDs = map[string]string{"relay/model-2": "vendor-c/model-2-renamed"}
			if err := settings.Save(st); err != nil {
				t.Error(err)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"id":"x","model":`+strconv.Quote(b.Model)+
			`,"choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":5,"completion_tokens":3}}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(relay.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k",
		Models: []string{"model-2"}, Anthropic: relay.URL}); err != nil {
		t.Fatal(err)
	}
	s := New()
	turn := func() Route {
		t.Helper()
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(
			`{"model":"relay/model-2","max_tokens":1024,"stream":true,`+
				`"messages":[{"role":"user","content":"hi"}]}`)))
		if rec.Code != 200 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		return lastRoute(s)
	}

	// the first turn went out under the names that stood when it came in, and
	// is judged against those and not the ones given since: read afresh at
	// every place it looks, its own record of the reply would name the model
	// the relay never answered for
	route := turn()
	if got := seen; len(got) != 1 || got[0] != "model-2" {
		t.Fatalf("the relay was asked for %v; the first turn goes out under the names it came in with", got)
	}
	if route.Served != "model-2" || route.Swapped {
		t.Errorf("the relay answered with the model the turn went out under, which is no swap: %+v", route)
	}
	// and the next turn is the one the name given mid-flight is for
	route = turn()
	if got := seen; len(got) != 2 || got[1] != "vendor-c/model-2-renamed" {
		t.Fatalf("the relay was asked for %v; the second turn goes out under the name given", got)
	}
	if route.Served != "vendor-c/model-2-renamed" || route.Swapped {
		t.Errorf("the relay answered with the name the turn went out under, which is no swap: %+v", route)
	}
}
