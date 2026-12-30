package gateway

import (
	"cmp"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// holdPeakClock holds the clock peak hours are read at.
func holdPeakClock(t *testing.T, at time.Time) {
	t.Helper()
	old := peakClock
	peakClock = func() time.Time { return at }
	t.Cleanup(func() { peakClock = old })
}

var utc8 = time.FixedZone("UTC+8", 8*3600)

// A plan used up with nothing to go on with is no place to go first: the
// GLM plan in its peak hours keeps its place ahead of it.
func TestPlanPeakStaysAheadOfAPlanUsedUp(t *testing.T) {
	forgetSinks(t)
	old := allowances
	defer func() { allowances = old }()
	allowances = func(string) map[string]provider.Allowance {
		return map[string]provider.Allowance{"a@x.com": {{Name: "5h", Used: 100, Span: 5 * time.Hour, Resets: time.Now().Add(time.Hour)}}}
	}
	holdPeakClock(t, time.Date(2026, 12, 10, 15, 0, 0, 0, utc8))
	s := &Server{}
	ms := []provider.Member{
		{ID: "z/glm-5.3", Model: "glm-5.3",
			Provider: provider.Provider{ID: "z", Preset: "zai", Chat: "https://api.z.ai/api/coding/paas/v4", Key: "k-z"}},
		{ID: "sub/glm-5.3", Model: "glm-5.3",
			Provider: provider.Provider{ID: "sub", Chat: "http://127.0.0.1:1/v1", Account: &provider.Account{Agent: "workbuddy", User: "a@x.com"}}},
	}
	out, pl := s.planGroup(provider.Group{ID: "g", Routing: provider.Ordered}, ms, provider.Chat)
	if out[0].p.ID != "z" || pl.order[0].PlanPeak != nil {
		t.Fatalf("order %s %s, trace %+v: the GLM plan went behind one used up", out[0].p.ID, out[1].p.ID, pl.order)
	}
}

// A conversation the GLM plan's member has cached stays on it when the
// plan's peak hours begin, in a group In order too, whose order otherwise
// gives a conversation to the first at its next turn whatever was cached
// (backToFirst): moving it would send the whole prompt again, uncached,
// to the other plan. A new conversation in the hours goes to the other
// plan. Once the hours are over, In order gives the conversation that
// began on the other plan back to the GLM plan, as it does after any
// stand-in.
func TestPlanPeakKeepsACachedConversation(t *testing.T) {
	fresh(t)
	sticks.Lock()
	sticks.m = map[string]stick{}
	sticks.Unlock()
	up := &cacheWriter{wrote: 3000}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	for _, p := range []provider.Provider{
		{ID: "glm", Name: "GLM", Key: "glm-key", Models: []string{"glm-5.3"}, Anthropic: srv.URL + "/v1", Billing: provider.BillingPlan},
		{ID: "other", Name: "Other", Key: "other-key", Models: []string{"glm-5.3"}, Anthropic: srv.URL + "/v1", Billing: provider.BillingPlan},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := provider.SaveGroup(provider.Group{ID: "glm", Name: "glm", Routing: provider.Ordered, Members: []string{"glm/glm-5.3", "other/glm-5.3"}}); err != nil {
		t.Fatal(err)
	}
	forgetRouting()
	// the test server stands in for Z.ai: the glm provider's plan is in
	// peak hours while inPeak is
	inPeak := false
	oldPeak := planPeakOf
	planPeakOf = func(p *provider.Provider, model string, at time.Time) time.Time {
		if inPeak && p.ID == "glm" {
			return at.Add(time.Hour)
		}
		return time.Time{}
	}
	t.Cleanup(func() { planPeakOf = oldPeak })
	s := New()
	t.Cleanup(s.subscription.abortAll)
	h := s.Handler()
	convs := map[string]string{}
	ask := func(session string) (string, *Affinity) {
		t.Helper()
		conv := cmp.Or(convs[session], `{"role":"user","content":"fix the bug"}`)
		body := `{"model":"group/glm","max_tokens":100,"messages":[` + conv + `]}`
		r := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body))
		r.Header.Set("x-claude-code-session-id", session)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", session, rec.Code, rec.Body)
		}
		convs[session] = conv + `,{"role":"assistant","content":"done"},{"role":"user","content":"and ` + strconv.Itoa(len(conv)) + `"}`
		who := "nobody"
		switch out := rec.Body.String(); {
		case strings.Contains(out, "from glm-key"):
			who = "glm"
		case strings.Contains(out, "from other-key"):
			who = "other"
		}
		return who, s.trace.routes[len(s.trace.routes)-1].Affinity
	}
	if who, _ := ask("s-1"); who != "glm" {
		t.Fatalf("off peak, turn 1 went to %s", who)
	}
	inPeak = true
	if who, a := ask("s-1"); who != "glm" || a == nil || a.Why == "order" {
		t.Fatalf("peak hours begun: the cached conversation went to %s (affinity %+v), want kept on glm", who, a)
	}
	if who, _ := ask("s-2"); who != "other" {
		t.Fatalf("a new conversation in peak hours went to %s, want other", who)
	}
	if who, _ := ask("s-2"); who != "other" {
		t.Fatalf("its next turn in peak hours went to %s, want other", who)
	}
	inPeak = false
	if who, a := ask("s-2"); who != "glm" || a == nil || a.Why != "order" {
		t.Fatalf("peak hours over: the conversation begun in them went to %s (affinity %+v), want back to glm, In order", who, a)
	}
}
