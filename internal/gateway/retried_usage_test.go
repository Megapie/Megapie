package gateway

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

func TestHandoffAcrossDeepSeekPeak(t *testing.T) {
	fresh(t)
	if err := provider.SetModelPrice("*/deepseek-flash", &catalog.Price{Input: 2, Output: 8}); err != nil {
		t.Fatal(err)
	}
	year, month, day := historyNoon(t).Date()
	peak := time.Date(year, month, day, 1, 0, 0, 0, time.UTC)
	route := Route{ID: 1, Time: peak.Add(-time.Second)}
	call := Call{Route: route.ID, Time: route.Time, Status: 400, Usage: Usage{Input: 1e6}}
	bill := generationUsage{
		target:  usageTarget{provider: "deepseek", model: "deepseek-flash"},
		attempt: &Try{Start: peak}, reply: &holdWriter{},
	}
	bill.handoff(httptest.NewRequest("POST", "/v1/chat/completions", nil), &call, &trace{}, &route)
	route.Done = true
	saveRoute(route)
	_, saved, _ := History(historyDay(route.Time))
	if len(saved) != 1 || len(saved[0].Usage) != 1 {
		t.Fatalf("expected one billable attempt, got %+v", saved)
	}
	price := usage.NewPricer()
	ledger := price(usage.Load(time.Time{}))
	history := price([]usage.Record{saved[0].Usage[0].PricingRecord(saved[0].Time)})
	if ledger.Cost != 4 || history.Cost != 4 {
		t.Fatalf("ledger $%v, routing history $%v, want $4 at peak", ledger.Cost, history.Cost)
	}
}

func TestFinalAttemptUsesItsOwnPriceWindow(t *testing.T) {
	fresh(t)
	if err := provider.SetModelPrice("*/deepseek-flash", &catalog.Price{Input: 2, Output: 8}); err != nil {
		t.Fatal(err)
	}
	y, m, d := historyNoon(t).Date()
	peak := time.Date(y, m, d, 1, 0, 0, 0, time.UTC)
	route := Route{ID: 1, Time: peak.Add(-time.Second), Done: true}
	call := Call{Route: route.ID, Time: route.Time, Status: 200, Usage: Usage{Input: 1_000_000}}
	bill := generationUsage{
		target:  usageTarget{provider: "deepseek", model: "deepseek-flash"},
		attempt: &Try{Start: peak}, reply: &holdWriter{},
	}
	route.Usage = bill.charges(&call)
	saveRoute(route)
	bill.finish(httptest.NewRequest("POST", "/v1/chat/completions", nil), &call, 2, nil)
	rows := usage.Load(time.Time{})
	_, saved, _ := History(historyDay(route.Time))
	if len(rows) != 1 || !rows[0].Time.Equal(route.Time) || rows[0].Tries != 2 || len(saved) != 1 || len(saved[0].Usage) != 1 {
		t.Fatalf("one retried request at ingress, got %+v and %d routes", rows, len(saved))
	}
	price := usage.NewPricer()
	ledger := price(rows)
	history := price([]usage.Record{saved[0].Usage[0].PricingRecord(saved[0].Time)})
	if ledger.Cost != 4 || history.Cost != 4 {
		t.Fatalf("ledger $%v, routing history $%v, want $4 at peak", ledger.Cost, history.Cost)
	}
}

const retryAsk = `{"model":"auto/m","stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}]}`

func TestRetriedRequestCountsOnce(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{200, "text/event-stream", anthropicRefusal}}}
	b := &scripted{replies: []reply{{500, "application/json", `{"error":{"message":"overloaded"}}`}}}
	c := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
	scriptedOn(t, "a", provider.Anthropic, a)
	scriptedOn(t, "b", provider.Anthropic, b)
	scriptedOn(t, "c", provider.Anthropic, c)
	orderedTestGroup(t, "m", "a/m", "b/m", "c/m")
	s := New()
	code, body := sendTo(s, "/v1/responses", retryAsk)
	if code != 200 || a.n != 1 || b.n != 0 || c.n != 0 || !strings.Contains(body, "response.incomplete") || !strings.Contains(body, "content_filter") {
		t.Fatalf("refusal %d %.300s, calls %d/%d/%d", code, body, a.n, b.n, c.n)
	}
	recs := usage.Load(time.Time{})
	if len(recs) != 1 || recs[0].Provider != "a" || recs[0].HandedOn || recs[0].RetriedRequest() || recs[0].Status != 200 || len(lastRoute(s).Tries) != 1 || lastRoute(s).Tries[0].Fail != failRefused || recs[0].Input != 3 || recs[0].CacheRead != 237000 || recs[0].CacheWrite != 47000 || recs[0].Output != 2 {
		t.Fatalf("refusal charge: %+v", recs)
	}
	bq := quotaAccounts(t, func(acct string, n int) reply {
		if acct == "1" {
			return reply{429, "application/json", backendOut}
		}
		return reply{200, "text/event-stream", codexAnswer}
	})
	s = New()
	r := turnAs(s, true, "auto/gpt-5.5")
	if got := bq.got(); r.Code != 200 || !strings.Contains(r.Body.String(), "response.completed") || got != "1 2" {
		t.Fatalf("%d %s, accounts %s", r.Code, r.Body, got)
	}
	route := lastRoute(s)
	recs = usage.Load(time.Time{})
	if len(route.Tries) != 2 || len(recs) != 2 || recs[0].Account() != "me@example.com" || recs[0].RouteID != route.ID || !recs[0].HandedOn || recs[0].Status != 429 || !strings.Contains(recs[0].Error, "usage limit") || recs[1].Account() != "b@example.com" || recs[1].RouteID != route.ID || recs[1].HandedOn || recs[1].Status != 200 || recs[1].Tries != 2 {
		t.Fatalf("quota switch: %+v", recs)
	}
	_, sum, _ := usage.Ledger(usage.All, usage.Filter{})
	if sum.Calls != 1 || sum.Errors != 0 || sum.Retried != 1 {
		t.Fatalf("ledger counts %d calls, %d failed, %d retried", sum.Calls, sum.Errors, sum.Retried)
	}
	if rows, _, _ := usage.Ledger(usage.All, usage.Filter{Failed: true}); len(rows) != 2 {
		t.Fatalf("failed filter leaves out the group quota exchange: %+v", rows)
	}
	if rows, _, _ := usage.Ledger(usage.All, usage.Filter{Retried: true}); len(rows) != 1 || rows[0].Account() != "b@example.com" {
		t.Fatalf("retried filter: %+v", rows)
	}

	// one provider, failing outright: one request, one failure
	fresh(t)
	x := &scripted{replies: []reply{{400, "application/json", `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`}}}
	scriptedOn(t, "x", provider.Anthropic, x)
	code, body = sendTo(New(), "/v1/messages", `{"model":"x/m","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 400 || x.n != 1 || !strings.Contains(body, "bad") {
		t.Fatalf("%d %s", code, body)
	}
	_, sum, _ = usage.Ledger(usage.All, usage.Filter{})
	if sum.Calls != 1 || sum.Errors != 1 || sum.Retried != 0 {
		t.Fatalf("outright failure counts %d calls, %d failed, %d retried", sum.Calls, sum.Errors, sum.Retried)
	}
	if rows, _, _ := usage.Ledger(usage.All, usage.Filter{Failed: true}); len(rows) != 1 || rows[0].HandedOn || rows[0].Tries > 1 {
		t.Fatalf("failed filter: %+v", rows)
	}
}

func TestGroupMemberFailedTryHasItsRow(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		said   string
	}{
		{429, `{"type":"error","error":{"type":"rate_limit_error","message":"Number of request tokens has exceeded your per-minute rate limit"}}`, "per-minute rate limit"},
		{529, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded right now"}}`, "Overloaded right now"},
	} {
		t.Run(strconv.Itoa(c.status), func(t *testing.T) {
			fresh(t)
			a := &scripted{replies: []reply{{c.status, "application/json", c.body}}}
			b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
			scriptedOn(t, "a", provider.Anthropic, a)
			scriptedOn(t, "b", provider.Anthropic, b)
			orderedTestGroup(t, "m", "a/m", "b/m")
			s := New()
			code, body := sendTo(s, "/v1/responses", retryAsk)
			if code != c.status || !strings.Contains(body, c.said) || a.n != 1 || b.n != 0 {
				t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.n)
			}
			route := s.trace.routes[len(s.trace.routes)-1]
			recs := usage.Load(time.Time{})
			n := len(recs)
			if n != 1 || recs[0].Provider != "a" || recs[0].HandedOn || recs[0].Status != c.status || recs[0].Input+recs[0].Output != 0 || recs[0].RetriedRequest() || !strings.Contains(recs[0].Error, c.said) || recs[0].RouteID != route.ID || len(route.Tries) != 1 {
				t.Fatalf("request: %+v", recs)
			}
			rows, sum, _ := usage.Ledger(usage.All, usage.Filter{})
			if len(rows) != n || sum.Calls != 1 || sum.Errors != 1 || sum.Retried != 0 || sum.CacheUnknownCalls != 0 {
				t.Fatalf("requests page: %d rows, %d calls, %d failed, %d retried, %d left out of the hit rate", len(rows), sum.Calls, sum.Errors, sum.Retried, sum.CacheUnknownCalls)
			}
			for _, r := range rows {
				if r.Provider == "a" && (r.HandedOn || r.Status != c.status || !strings.Contains(r.Error, c.said)) {
					t.Fatalf("a's row on the requests page: %+v", r)
				}
			}
		})
	}
}

// answersOf is recs without the rows of tries that failed and handed their
// request on (usage.Record.HandedOn): the rows of the requests themselves.
func answersOf(recs []usage.Record) (answers, handedOn []usage.Record) {
	for _, r := range recs {
		if r.HandedOn {
			handedOn = append(handedOn, r)
		} else {
			answers = append(answers, r)
		}
	}
	return answers, handedOn
}

func TestIneligibleFallbackDoesNotDuplicateUsage(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{502, "", busy502}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	scriptedOn(t, "a", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	p, err := provider.Find("b")
	if err != nil {
		t.Fatal(err)
	}
	p.MaxSessions = 1
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	setOwnFallback(t, "a", "b/m")
	h := New().Handler()
	ask := func(id, session string) int {
		body := `{"model":"` + id + `/m","messages":[{"role":"user","content":"hi"}]}`
		return keysCall(h, "POST", "/v1/chat/completions", fromHere, "", body, "x-session-id", session).Code
	}
	if code := ask("b", "occupied"); code != 200 {
		t.Fatalf("first conversation: %d", code)
	}
	if code := ask("a", "next"); code != 502 || a.n != 1 || b.n != 1 {
		t.Fatalf("status %d, calls a=%d b=%d", code, a.n, b.n)
	}
	var rows []usage.Record
	for _, row := range usage.Load(time.Time{}) {
		if row.Requested == "a/m" {
			rows = append(rows, row)
		}
	}
	if len(rows) != 1 || rows[0].HandedOn || rows[0].Status != 502 || rows[0].Tries != 0 {
		t.Fatalf("one upstream failure should produce one final row, got %d rows", len(rows))
	}
}

func TestFullFallbackKeepsTheActualFailure(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{502, "", busy502}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	scriptedOn(t, "a", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	p, err := provider.Find("b")
	if err != nil {
		t.Fatal(err)
	}
	one := 1
	p.MaxConcurrency, p.NoQueue = &one, true
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	setOwnFallback(t, "a", "b/m")
	s := New()
	slot, _, err := s.lanes.take(t.Context(), "b#"+provider.KeyID("k"), 1, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer slot.discard()
	w := keysCall(s.Handler(), "POST", "/v1/chat/completions", fromHere, "", `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`)
	route := lastRoute(s)
	if a.n != 1 || b.n != 0 || len(route.Tries) != 1 || route.Tries[0].Status != 502 {
		t.Fatalf("a=%d b=%d route=%+v", a.n, b.n, route.Tries)
	}
	if w.Code != 502 || route.Status != w.Code || route.Provider != "a" {
		t.Errorf("client got %d %s, route says %s %d", w.Code, w.Body.String(), route.Provider, route.Status)
	}
	rows := usage.Load(time.Time{})
	if len(rows) != 1 || rows[0].HandedOn || rows[0].Rejected || rows[0].Provider != "a" || rows[0].Status != 502 || rows[0].RouteID != route.ID {
		for _, r := range rows {
			t.Logf("provider=%s status=%d handedOn=%t rejected=%t", r.Provider, r.Status, r.HandedOn, r.Rejected)
		}
		t.Errorf("expected a single final record for the only provider that took the request, got %d", len(rows))
	}
}
