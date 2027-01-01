package gateway

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
	"github.com/yetone/magpie/internal/usage"
)

// The model id a request went out to the vendor under, when it is another
// than the model magpie asked the provider for, is kept with the try and the
// ledger's row, and named in the CSV: a name the user gave the model
// upstream goes out in place of magpie's (daoche_wuzui on X asked to see
// whether a request went out as a model with a suffix). A request that went
// out as the model keeps none, and a vendor saying a sent model in magpie's
// header is not taken at its word: only a plugin says what it sent.
func TestUpstreamNameSentIsKept(t *testing.T) {
	fresh(t)

	var seen asked
	relay := asking(t, &seen)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Model string `json:"model"`
		}
		json.NewDecoder(r.Body).Decode(&b)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set(provider.SentModelHeader, "spoofed")
		io.WriteString(w, `data: {"id":"x","model":"`+b.Model+`","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":5,"completion_tokens":3}}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(other.Close)

	for _, p := range []provider.Provider{
		{ID: "relay-b", Name: "Relay B", Key: t.Name(), Models: []string{"model-2"}, Chat: relay.URL},
		{ID: "other", Name: "Other", Key: "k", Models: []string{"model-2"}, Chat: other.URL},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	nameUpstream(t, "relay-b/model-2", "vendor-c/model-2-preview")

	s := New()
	ask := func(model string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(
			`{"model":"`+model+`","max_tokens":1024,"stream":true,`+
				`"messages":[{"role":"user","content":"hi"}]}`))
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s: status %d: %s", model, rec.Code, rec.Body.String())
		}
		return rec
	}

	ask("relay-b/model-2")
	if got := seen.all(); len(got) != 1 || got[0] != "vendor-c/model-2-preview" {
		t.Fatalf("the relay was asked for %v; want the upstream name", got)
	}
	if tr := lastRoute(s).Tries; len(tr) != 1 || tr[0].Wire != "vendor-c/model-2-preview" || tr[0].Model != "model-2" {
		t.Errorf("the try keeps %+v; want model-2 sent as vendor-c/model-2-preview", tr)
	}

	rec := ask("other/model-2")
	if got := rec.Header().Get(provider.SentModelHeader); got != "" {
		t.Errorf("the agent was told the sent model %q", got)
	}
	if tr := lastRoute(s).Tries; len(tr) != 1 || tr[0].Wire != "" {
		t.Errorf("a try that went out as its model keeps %+v; want no sent name, and none a vendor said", tr)
	}

	rows := usage.Load(time.Time{})
	wire := map[string]string{}
	for _, r := range rows {
		wire[r.Provider] = r.Wire
	}
	if len(rows) != 2 || wire["relay-b"] != "vendor-c/model-2-preview" || wire["other"] != "" {
		t.Fatalf("the ledger keeps %v; want relay-b's sent name alone", wire)
	}

	var buf bytes.Buffer
	var led []usage.Row
	for _, r := range rows {
		led = append(led, usage.Row{Record: r})
	}
	if err := usage.WriteCSV(&buf, led); err != nil {
		t.Fatal(err)
	}
	recs, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	col := slices.Index(recs[0], "sent_model")
	pcol := slices.Index(recs[0], "provider")
	if col < 0 {
		t.Fatalf("the CSV has no sent_model column: %v", recs[0])
	}
	for _, r := range recs[1:] {
		want := map[string]string{"relay-b": "vendor-c/model-2-preview"}[r[pcol]]
		if r[col] != want {
			t.Errorf("the CSV's %s row says sent_model %q, want %q", r[pcol], r[col], want)
		}
	}
}

func TestModelMappingOnlyChangesNewRequests(t *testing.T) {
	fresh(t)
	writeCatalog(t, `{"openai":{"id":"openai","models":{
		"sol":{"id":"sol","cost":{"input":2,"output":8}},
		"luna":{"id":"luna","cost":{"input":3,"output":30}}
	}}}`)
	var seen asked
	key := t.Name()
	serveOn(t, "relay", key, []string{"sol"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.record(r, key)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"x","model":"luna","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":1000}}`)
	}))
	s := New()
	type result struct {
		wire    string
		swapped bool
		cost    float64
	}
	want := map[int64]result{}
	var routes []Route
	// 1,000 tokens in and 1,000 out: sent as luna, luna's $3 and $30 a
	// million, 0.003 + 0.030. Sent as sol and answered by luna, the same.
	for _, tc := range []result{{"luna", false, 0.033}, {"", true, 0.033}} {
		nameUpstream(t, "relay/sol", tc.wire)
		if code, out := postAs(t, s, "", `{"model":"relay/sol","messages":[{"role":"user","content":"hi"}]}`); code != http.StatusOK {
			t.Fatalf("%d %s", code, out)
		}
		route := lastRoute(s)
		if len(route.Tries) != 1 || route.Tries[0].Wire != tc.wire || route.Served != "luna" || route.Swapped != tc.swapped || len(route.Usage) != 1 {
			t.Fatalf("wire %q: tries %+v, usage %+v", tc.wire, route.Tries, route.Usage)
		}
		want[route.ID] = tc
		routes = append(routes, route)
	}
	if got := seen.all(); !slices.Equal(got, []string{"luna", "sol"}) {
		t.Fatalf("upstream received %v", got)
	}

	check := func(rate float64) {
		t.Helper()
		price := usage.NewPricer()
		for _, route := range routes {
			got := price([]usage.Record{route.Usage[0].PricingRecord(route.Time)})
			if cost := want[route.ID].cost * rate; got.Unpriced != 0 || math.Abs(got.Cost-cost) > 1e-9 {
				t.Errorf("route %d cost %v, want %v", route.ID, got.Cost, cost)
			}
		}
		page := usage.QueryPage(usage.All, usage.Filter{}, 0, 10)
		for name, rows := range map[string][]usage.Row{"requests": page.Rows, "ledger": usage.LedgerOf(usage.All, usage.Filter{}).Rows} {
			if len(rows) != 2 {
				t.Fatalf("%s has %d rows", name, len(rows))
			}
			for _, row := range rows {
				tc, ok := want[row.RouteID]
				tc.cost *= rate
				if !ok || row.Wire != tc.wire || row.Swapped != tc.swapped || !row.Priced || math.Abs(row.Cost-tc.cost) > 1e-9 {
					t.Errorf("%s route %d sent %q swapped %v cost %v, want %+v", name, row.RouteID, row.Wire, row.Swapped, row.Cost, tc)
				}
			}
		}
	}
	check(1)
	if err := provider.SetEndpointPriceRate("relay", provider.Chat, new(0.5)); err != nil {
		t.Fatal(err)
	}
	check(0.5)
	if err := provider.SetKeyPriceRate("relay", provider.KeyID(key), new(0.25)); err != nil {
		t.Fatal(err)
	}
	check(0.25)
	for _, rate := range []float64{7, 0} {
		if err := provider.SetModelPrice("relay/sol", &catalog.Price{Input: rate, Output: rate}); err != nil {
			t.Fatal(err)
		}
		for id, tc := range want {
			tc.cost = rate * .002
			want[id] = tc
		}
		check(0.25)
	}
}

// What a call cost is told by the model it went out as, and by what the user
// said of that model, by whichever id they list it since. Each call here is a
// million tokens in and none out, so it costs its model's input price: cheap's
// $1; odd's $7, which no list has and the user set; twin's $1, said to be the
// same as cheap. Only a call made after the change goes to dear, at $100.
func TestPastCallsKeepTheirCostWhateverTheirModelIsListedBy(t *testing.T) {
	fresh(t)
	writeCatalog(t, `{"openai":{"id":"openai","models":{
		"cheap":{"id":"cheap","cost":{"input":1,"output":1}},
		"dear":{"id":"dear","cost":{"input":100,"output":100}}
	}}}`)
	serveOn(t, "relay", t.Name(), []string{"cheap", "dear", "odd", "twin"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Model string }
		json.NewDecoder(r.Body).Decode(&b)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"x","model":%q,"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000000,"completion_tokens":0}}`, b.Model)
	}))
	list := func(model, id string) {
		t.Helper()
		if _, _, err := provider.SetModelID("relay/"+model, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.SetModelPrice("relay/odd", &catalog.Price{Input: 7}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetModelPrefs("relay", map[string]provider.ModelPref{"twin": {Same: new("cheap")}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	var want []float64
	ask := func(model string, cost float64) {
		t.Helper()
		if code, out := postAs(t, s, "", `{"model":"relay/`+model+`","messages":[{"role":"user","content":"hi"}]}`); code != http.StatusOK {
			t.Fatalf("%s: %d %s", model, code, out)
		}
		want = append(want, cost)
	}
	check := func(when string) {
		t.Helper()
		sum := 0.0
		for _, c := range want {
			sum += c
		}
		page := usage.QueryPage(usage.All, usage.Filter{}, 0, 100)
		for name, rows := range map[string][]usage.Row{"ledger": usage.LedgerOf(usage.All, usage.Filter{}).Rows, "requests": page.Rows} {
			if len(rows) != len(want) {
				t.Fatalf("%s: %s has %d rows, want %d", when, name, len(rows), len(want))
			}
			for i, row := range rows { // newest first
				if cost := want[len(want)-1-i]; !row.Priced || math.Abs(row.Cost-cost) > 1e-9 {
					t.Errorf("%s: %s has the call to %s, sent as %q, at $%.2f (priced %v), want $%.2f", when, name, row.Model, row.Wire, row.Cost, row.Priced, cost)
				}
			}
		}
		if got := usage.Summarize(usage.All).Cost; math.Abs(got-sum) > 1e-9 {
			t.Errorf("%s: the overview counts $%.2f, want $%.2f", when, got, sum)
		}
	}

	ask("odd", 7)
	ask("twin", 1)
	list("cheap", "fast")
	ask("fast", 1)
	list("odd", "mine")
	ask("mine", 7)
	list("twin", "both")
	ask("both", 1)
	check("each given an id")
	list("dear", "fast")
	check("fast given to dear")
	ask("fast", 100)
	check("fast asked of dear")
	list("mine", "yours")
	list("both", "pair")
	check("given another id")
	list("fast", "")
	list("yours", "")
	list("pair", "")
	check("each listed by its own id again")
}

func TestRelayKeepsTheModelSentBeforeAListRefresh(t *testing.T) {
	fresh(t)
	writeCatalog(t, `{"google":{"id":"google","models":{"gemini-4-argon":{"id":"gemini-4-argon"}}}}`)
	var seen asked
	key := t.Name()
	serveOn(t, "relay", key, []string{"gemini-4-argon"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := seen.record(r, key)
		if id == "" {
			http.Error(w, "missing model", http.StatusBadRequest)
			return
		}
		if err := catalog.SaveLive("relay", "", []catalog.Model{{ID: "gemini-4-argon"}}); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"x","model":%q,"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`, id)
	}))
	if err := catalog.SaveLive("relay", "", []catalog.Model{{ID: "gemini-4-argon-high"}, {ID: "gemini-4-argon-low"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	if code, out := postAs(t, s, "", `{"model":"relay/gemini-4-argon","reasoning_effort":"high","messages":[{"role":"user","content":"hi"}]}`); code != http.StatusOK {
		t.Fatalf("%d %s", code, out)
	}
	const want = "gemini-4-argon-high"
	if got := seen.all(); !slices.Equal(got, []string{want}) {
		t.Fatalf("upstream received %v, want %q", got, want)
	}
	if tr := lastRoute(s).Tries; len(tr) != 1 || tr[0].Wire != want || tr[0].Swapped {
		t.Errorf("route lost the sent model %q after the list changed: %+v", want, tr)
	}
	if rows := usage.QueryPage(usage.All, usage.Filter{}, 0, 10).Rows; len(rows) != 1 || rows[0].Wire != want || rows[0].Swapped {
		t.Errorf("requests lost the sent model %q after the list changed: %+v", want, rows)
	}
}

// A plugin that sends the vendor another id than the model it was asked for
// — Antigravity's sends a family as the variant the effort picks from the
// account's own list — says so in provider.SentModelHeader, and the try and
// the ledger keep it. The header is magpie's: the agent never sees it.
func TestPluginSentModelIsKept(t *testing.T) {
	bun := testenv.Bun(t)
	fresh(t)
	writeCatalog(t, `{"fakeco":{"id":"fakeco","models":{"fake-1":{"id":"fake-1"}}}}`)
	t.Setenv("MAGPIE_BUN", bun)
	t.Cleanup(plugin.Settle)

	var reply atomic.Value
	up := testenv.FakeVendor(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		say, _ := reply.Load().(string)
		if say != "" {
			w.Header().Set(provider.SentModelHeader, say)
		}
		served := "fake-1"
		if say == "vendor-deployment" {
			served = say
		}
		fmt.Fprint(w, `data: {"id":"c","object":"chat.completion.chunk","model":"`+served+`","choices":[{"index":0,"delta":{"role":"assistant","content":"hi there"},"finish_reason":null}]}`+"\n\n")
		fmt.Fprint(w, `data: {"id":"c","object":"chat.completion.chunk","model":"`+served+`","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`+"\n\ndata: [DONE]\n\n")
	}))
	defer up.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := provider.StartPluginSignIn("fakeco", 1, map[string]string{"where": "work", "team": "full"})
	if err != nil {
		t.Fatal(err)
	}
	if err := provider.SubmitSignInCallback(st.ID, "good"); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}

	s := New()
	for _, c := range []struct{ said, want string }{
		{"fake-1-high", "fake-1-high"},
		{"vendor-deployment", "vendor-deployment"},
		// a plugin saying the model it was asked for sent nothing else
		{"fake-1", ""},
		{"", ""},
	} {
		reply.Store(c.said)
		for _, stream := range []bool{false, true} {
			body := `{"model":"fakeco/fake-1","messages":[{"role":"user","content":"hello"}]`
			if stream {
				body += `,"stream":true`
			}
			req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body+"}"))
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			if rec.Code != 200 || !strings.Contains(rec.Body.String(), "hi there") {
				t.Fatalf("said %q, stream %v: %d %s", c.said, stream, rec.Code, rec.Body)
			}
			if got := rec.Header().Get(provider.SentModelHeader); got != "" {
				t.Errorf("said %q, stream %v: the agent was told the sent model %q", c.said, stream, got)
			}
			if tr := lastRoute(s).Tries; len(tr) != 1 || tr[0].Wire != c.want || tr[0].Swapped {
				t.Errorf("said %q, stream %v: the try keeps %+v; want sent as %q without a swap", c.said, stream, tr, c.want)
			}
			if got := lastUsage(t).Wire; got != c.want {
				t.Errorf("said %q, stream %v: the ledger's last row keeps %q; want %q", c.said, stream, got, c.want)
			}
		}
	}
}
