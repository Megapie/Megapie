package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// decideFleet is System One APIs whose every key answers as status says
// (200 when unset), and the keys asked in turn.
type decideFleet struct {
	mu     sync.Mutex
	status map[string]int
	asked  []string
}

func (f *decideFleet) set(key string, code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[key] = code
}

func (f *decideFleet) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.asked
	f.asked = nil
	return out
}

func (f *decideFleet) serve() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/systemone" {
			http.NotFound(w, r)
			return
		}
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		var q struct{ Model string }
		json.NewDecoder(r.Body).Decode(&q)
		f.mu.Lock()
		f.asked = append(f.asked, key)
		code := f.status[key]
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if code != 0 && code != 200 {
			w.WriteHeader(code)
			io.WriteString(w, `{"detail":{"message":"no capacity for `+key+`"}}`)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"model": q.Model, "answers": map[string]any{
			"levels": map[string]any{"type": "noul", "noul": 0},
			"intent": map[string]any{"type": "choice", "choice": "bug", "confidence": 0.9}},
			"usage": map[string]int{"input_tokens": 10, "output_tokens": 2}})
	}))
}

// A routing group of decision models answers /v1/systemone (ARNO on
// Discord): its keys and accounts asked in the group's order, one that
// fails as a chat's would resting and the next asked, every try in the
// routing log; asked by "group/<id>" or by the group's name.
func TestSystemOneDecisionGroupFailsOver(t *testing.T) {
	fresh(t)
	f := &decideFleet{status: map[string]int{}}
	a, b := f.serve(), f.serve()
	defer a.Close()
	defer b.Close()
	for _, p := range []provider.Provider{
		// a decision provider alone, two keys: each one a try of its own
		{ID: "ja", Name: "JA", Key: "ka1", Keys: []provider.KeyAccount{{Key: "ka2"}}, Decide: a.URL + "/v1"},
		{ID: "jb", Name: "JB", Key: "kb", Decide: b.URL + "/v1"},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "jev-latest", "ja/jev-latest", "jb/jev-latest")
	s := New()
	call := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer MegaPie")
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	const ask = `{"model":%q,"state":{"message":"hi"},"questions":{"intent":{"type":"choice"}}}`
	f.set("ka1", 429)
	f.set("ka2", 503)
	rec := call("/v1/systemone", strings.Replace(ask, "%q", `"auto/jev-latest"`, 1))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"choice":"bug"`) {
		t.Fatalf("group: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(f.took(), ","); got != "ka1,ka2,kb" {
		t.Fatalf("asked %s, want ka1,ka2,kb", got)
	}
	if n := len(s.trace.routes); n != 1 {
		t.Fatalf("traced %d", n)
	}
	r := s.trace.routes[0]
	if r.Model != "auto/jev-latest" || r.Group == nil || r.Provider != "jb" || !r.Done || r.Status != 200 || len(r.Tries) != 3 {
		t.Fatalf("route %+v", r)
	}
	for i, want := range []int{429, 503, 200} {
		try := r.Tries[i]
		if try.Status != want || try.Model != "jev-latest" || (want != 200) != (try.Rest != nil) {
			t.Errorf("try %d: %+v, want %d, a rest when it failed", i, try, want)
		}
	}
	if len(r.Usage) != 1 || r.Usage[0].Provider != "jb" || r.Usage[0].PricingRecord(time.Time{}).ProviderKeyID != provider.KeyID("kb") {
		t.Fatalf("usage %+v", r.Usage)
	}
	rows := usageRows(t, "", 1)
	if len(rows) != 1 || rows[0].RouteID != r.ID || rows[0].Tries != len(r.Tries) || !rows[0].RetriedRequest() ||
		rows[0].ProviderKeyID != provider.KeyID("kb") || rows[0].Input != 10 || rows[0].Output != 2 {
		t.Fatalf("Usage should count one decision on the third key: %+v", rows)
	}
	// the two that failed rest: by the group's name, the one that answered
	// goes first
	rec = call("/v1/systemone", strings.Replace(ask, "%q", `"jev-latest"`, 1))
	if rec.Code != 200 {
		t.Fatalf("by name: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(f.took(), ","); got != "kb" {
		t.Fatalf("by name asked %s, want kb", got)
	}
	// all failing: the one not resting tried, then of those resting only
	// the one back soonest (ka1, rested first, #1799), and the last
	// one's answer passed on
	f.set("kb", 429)
	rec = call("/v1/systemone", strings.Replace(ask, "%q", `"auto/jev-latest"`, 1))
	if got := strings.Join(f.took(), ","); got != "kb,ka1" {
		t.Fatalf("all failing asked %s, want kb,ka1", got)
	}
	if rec.Code != 429 || !strings.Contains(rec.Body.String(), "no capacity for •••") {
		t.Fatalf("all failing: %d %s", rec.Code, rec.Body)
	}
	// a chat request to it is told where it is asked
	rec = call("/v1/chat/completions", `{"model":"auto/jev-latest","messages":[{"role":"user","content":"hi"}]}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "/v1/systemone") {
		t.Fatalf("chat to a decision group: %d %s", rec.Code, rec.Body)
	}
}

// One decision provider of several keys (fflake33 on Discord: TypeSafe Jev,
// Smart, a key out of quota) is asked over its keys in its routing's
// order, at /v1/systemone and as a group's classifier, as a decision
// group's members are: the key refused rests, the next answers, and the
// next request asks the one that answered first.
func TestDecisionProviderKeysFailOver(t *testing.T) {
	for _, routing := range []string{"", provider.Ordered} {
		t.Run("routing="+routing, func(t *testing.T) {
			fresh(t)
			f := &decideFleet{status: map[string]int{}}
			up := f.serve()
			defer up.Close()
			for _, p := range []provider.Provider{
				{ID: "jev", Name: "TypeSafe Jev", Key: "k1", Keys: []provider.KeyAccount{{Key: "k2"}}, Decide: up.URL + "/v1", Routing: routing},
			} {
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			s := New()
			call := func() *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				req := httptest.NewRequest("POST", "/v1/systemone", strings.NewReader(`{"model":"jev/jev-latest","state":{"message":"hi"},"questions":{"intent":{"type":"choice"}}}`))
				req.Header.Set("Authorization", "Bearer MegaPie")
				s.Handler().ServeHTTP(rec, req)
				return rec
			}
			// the first key out of quota: the second answers
			f.set("k1", 429)
			if rec := call(); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"choice":"bug"`) {
				t.Fatalf("systemone: %d %s", rec.Code, rec.Body)
			}
			if got := strings.Join(f.took(), ","); got != "k1,k2" {
				t.Fatalf("asked %s, want k1,k2", got)
			}
			r := s.trace.routes[len(s.trace.routes)-1]
			if r.Model != "jev/jev-latest" || r.Group != nil || !r.Done || r.Status != 200 || len(r.Tries) != 2 || r.Tries[0].Rest == nil || r.Tries[1].Rest != nil {
				t.Fatalf("route %+v", r)
			}
			if len(r.Usage) != 1 || r.Usage[0].Provider != "jev" {
				t.Fatalf("usage %+v", r.Usage)
			}
			// it rests: the next request asks the second alone
			if rec := call(); rec.Code != 200 {
				t.Fatalf("again: %d %s", rec.Code, rec.Body)
			}
			if got := strings.Join(f.took(), ","); got != "k2" {
				t.Fatalf("again asked %s, want k2", got)
			}
		})
	}
}

func keyDecisionGroup(t *testing.T) (*Server, *arkUp) {
	t.Helper()
	fresh(t)
	const base = "https://ark.cn-beijing.volces.com/api"
	for _, id := range []string{"east", "west"} {
		p := provider.Provider{ID: id, Name: id, Key: id + "-key", Chat: base + "/v3", Decide: base + "/v1", Models: []string{provider.ArkDecision, "chat"}}
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	g := provider.Group{ID: "decide", ListedAs: "Classify", Members: []string{"east/" + provider.ArkDecision, "west/" + provider.ArkDecision}, Routing: provider.Ordered}
	if err := provider.RestoreGroups([]provider.Group{g}); err != nil {
		t.Fatal(err)
	}
	up := &arkUp{next: http.DefaultTransport}
	s := New()
	s.client = &http.Client{Transport: up}
	return s, up
}

func keyDecision(h http.Handler, secret, model string) *httptest.ResponseRecorder {
	return keyDo(h, secret, "POST", "/v1/systemone", `{"model":"`+model+`","state":{"message":"hi"},"questions":{"intent":{"type":"choice"}}}`)
}

func TestGatewayKeyNamingADecisionGroup(t *testing.T) {
	s, up := keyDecisionGroup(t)
	h := s.Handler()
	keys, secrets := newCaller(t, "Given the group", "A chat model only")
	for i, ms := range [][]string{{"group/decide"}, {"east/chat"}} {
		if _, err := access.Update("models-key", access.Change{Key: keys[i].ID, Models: ms}); err != nil {
			t.Fatal(err)
		}
	}
	for _, model := range []string{"group/decide", "Classify"} {
		if w := keyDecision(h, secrets[0], model); w.Code != 200 || !strings.Contains(w.Body.String(), `"choice":"coding"`) {
			t.Fatalf("%s for the key naming it: %d %s", model, w.Code, w.Body)
		}
	}
	if got := len(up.got()); got != 2 {
		t.Fatalf("asked %d times, want 2", got)
	}
	if w := keyDecision(h, secrets[1], "group/decide"); w.Code != 403 {
		t.Fatalf("a key not naming the group: %d %s", w.Code, w.Body)
	}
	if got := len(up.got()); got != 2 {
		t.Fatalf("a refused key reached the provider: %v", up.got())
	}
}

// A deselected provider of the same decision model must never be asked.
func TestSystemOneDecisionGroupWithAMemberOff(t *testing.T) {
	fresh(t)
	f := &decideFleet{status: map[string]int{}}
	a, b := f.serve(), f.serve()
	defer a.Close()
	defer b.Close()
	for _, p := range []provider.Provider{
		{ID: "jev", Name: "Jev", Key: "kj", Decide: a.URL + "/v1", Models: []string{"jev-preview", "jev-latest"}},
		{ID: "unisound-jev", Name: "Unisound Jev", Key: "ku", Decide: b.URL + "/v1", Models: []string{"jev-latest"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "jev-latest", "jev/jev-latest")
	s := New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/systemone", strings.NewReader(`{"model":"auto/jev-latest","state":{"message":"hi"},"questions":{"intent":{"type":"choice"}}}`))
	req.Header.Set("Authorization", "Bearer MegaPie")
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"choice":"bug"`) {
		t.Fatalf("auto/jev-latest: %d %s", rec.Code, rec.Body)
	}
	if got := f.took(); !slices.Equal(got, []string{"kj"}) {
		t.Fatalf("asked %v: the Jev key, never the member switched off", got)
	}
	if r := s.trace.routes[0]; r.Model != "auto/jev-latest" || r.Group == nil || r.Provider != "jev" {
		t.Fatalf("route %+v", r)
	}
}
