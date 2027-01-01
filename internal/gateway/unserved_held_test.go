package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

const kiroInvalidModel404 = `{"type":"error","error":{"type":"not_found_error","message":"Invalid model ID: claude-opus-4.7 (INVALID_MODEL_ID)"}}`

func TestUnservedModelPassesEveryClientRequest(t *testing.T) {
	fresh(t)
	var badAsks, goodAsks atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Model == "claude-sonnet-5" {
			goodAsks.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(chatOK))
			return
		}
		badAsks.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(kiroInvalidModel404))
	}))
	t.Cleanup(srv.Close)

	if err := provider.Save(provider.Provider{
		ID: "kiro-mock", Name: "Kiro", Chat: srv.URL + "/v1", Key: "k",
		Models: []string{"claude-opus-4.7", "claude-sonnet-5"},
	}); err != nil {
		t.Fatal(err)
	}
	s := New()
	post := func(model string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		body := `{"model":"` + model + `","messages":[{"role":"user","content":"hi"}]}`
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))
		return rec
	}

	// Simulate the 29 retries in ~1 minute from plugins#2780.
	for i := range 29 {
		rec := post("kiro-mock/claude-opus-4.7")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("ask %d: status %d, want 404 (%s)", i+1, rec.Code, rec.Body)
		}
		if rec.Header().Get("Retry-After") != "" || rec.Body.String() != kiroInvalidModel404 || badAsks.Load() != int32(i+1) {
			t.Fatalf("request %d: %v %s, asked %d", i+1, rec.Header(), rec.Body, badAsks.Load())
		}
		if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Rest != nil || strings.Contains(r.Tries[0].Error, "Kiro: Kiro:") {
			t.Fatalf("request %d: %+v", i+1, r.Tries)
		}
	}

	// Sibling model on the same provider is unaffected.
	if rec := post("kiro-mock/claude-sonnet-5"); rec.Code != http.StatusOK || goodAsks.Load() != 1 {
		t.Fatalf("sibling model: status %d, goodAsks %d, body %s", rec.Code, goodAsks.Load(), rec.Body)
	}

	if s.Unrest("kiro-mock/claude-opus-4.7") {
		t.Fatal("gateway invented a model hold")
	}
	if rec := post("kiro-mock/claude-opus-4.7"); rec.Code != 404 || rec.Body.String() != kiroInvalidModel404 || badAsks.Load() != 30 {
		t.Fatalf("after sibling: %d %s (%d)", rec.Code, rec.Body, badAsks.Load())
	}
}

func TestGroupReturnsTimedLimitWithoutAskingAnotherMember(t *testing.T) {
	fresh(t)
	a := &scripted{
		limited: http.Header{"Retry-After": {"300"}},
		replies: []reply{
			{http.StatusTooManyRequests, "", `{"error":{"message":"rate limited"}}`},
		},
	}
	b := &scripted{replies: []reply{
		{http.StatusNotFound, "", kiroInvalidModel404},
		{http.StatusNotFound, "", kiroInvalidModel404},
	}}
	scriptedOn(t, "pa", provider.Chat, a)
	scriptedOn(t, "pb", provider.Chat, b)
	orderedTestGroup(t, "m", "pa/m", "pb/m")
	s := New()
	for i := range 5 {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)))
		if rec.Code != 429 || rec.Body.String() != a.replies[0].body || rec.Header().Get("Retry-After") != "300" || a.n != i+1 || b.n != 0 {
			t.Fatalf("request %d: %d %s, Retry-After %q, pa=%d pb=%d", i+1, rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"), a.n, b.n)
		}
	}
	c := &scripted{replies: []reply{
		{http.StatusBadRequest, "", modelscopeNoProvider400},
		{http.StatusBadRequest, "", modelscopeNoProvider400},
		{http.StatusBadRequest, "", modelscopeNoProvider400},
	}}
	scriptedOn(t, "pc", provider.Chat, c)
	for i := range 5 {
		code, body := postAs(t, s, "", `{"model":"pc/m","messages":[{"role":"user","content":"hi"}]}`)
		if code != http.StatusBadRequest || body != modelscopeNoProvider400 || c.n != i+1 {
			t.Fatalf("400 ask %d: code %d, body %s", i+1, code, body)
		}
	}
	if c.n != 5 {
		t.Fatalf("400 unserved asked %d times across 5 calls, want 5", c.n)
	}
}

func TestGroupReturnsEachUpstream404(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{
		{http.StatusNotFound, "", kiroInvalidModel404},
		{http.StatusNotFound, "", kiroInvalidModel404},
		{http.StatusNotFound, "", kiroInvalidModel404},
	}}
	b := &scripted{replies: []reply{
		{http.StatusNotFound, "", kiroInvalidModel404},
		{http.StatusNotFound, "", kiroInvalidModel404},
		{http.StatusNotFound, "", kiroInvalidModel404},
	}}
	scriptedOn(t, "ga", provider.Chat, a)
	scriptedOn(t, "gb", provider.Chat, b)
	orderedTestGroup(t, "m", "ga/m", "gb/m")
	s := New()
	for i := range 10 {
		code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
		if code != http.StatusNotFound || body != kiroInvalidModel404 || a.n != i+1 || b.n != 0 {
			t.Fatalf("ask %d: status %d (%s)", i+1, code, body)
		}
	}
	if a.n != 10 || b.n != 0 {
		t.Fatalf("group asked upstreams ga=%d gb=%d across 10 calls, want 10 and 0", a.n, b.n)
	}
}
