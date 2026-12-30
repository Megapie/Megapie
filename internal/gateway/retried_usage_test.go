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

// A request a group answered on its third member, after the first refused
// (its row kept for what it billed) and the second failed, is one request
// answered on a retry, not a failure (小一 on Discord): the refused try's
// row and each of the second's are marked handed on, and the answer's row
// says how many tries it took. A request that fails outright is the one
// failure.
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
	if code != 200 || a.n != 1 || b.n == 0 || c.n != 1 {
		t.Fatalf("%d %s (a %d, b %d, c %d)", code, body, a.n, b.n, c.n)
	}
	route := s.trace.routes[len(s.trace.routes)-1]
	if len(route.Tries) < 3 {
		t.Fatalf("tries: %+v", route.Tries)
	}
	recs := usage.Load(time.Time{})
	if n := len(recs); n != 2+b.n || recs[0].Provider != "a" || !recs[0].HandedOn || recs[0].Status != 400 ||
		recs[n-1].Provider != "c" || recs[n-1].HandedOn || recs[n-1].Status != 200 || recs[n-1].Tries != len(route.Tries) {
		t.Fatalf("usage (b asked %d times): %+v", b.n, recs)
	}
	for _, r := range recs[1 : len(recs)-1] {
		if r.Provider != "b" || !r.HandedOn || r.Status != 500 || !strings.Contains(r.Error, "overloaded") {
			t.Fatalf("b's try: %+v", r)
		}
	}
	_, sum, _ := usage.Ledger(usage.All, usage.Filter{})
	if sum.Calls != 1 || sum.Errors != 0 || sum.Retried != 1 {
		t.Fatalf("ledger counts %d calls, %d failed, %d retried", sum.Calls, sum.Errors, sum.Retried)
	}
	// Failed lists every request a try failed on, the ones a later try
	// answered too (d370bef98): every row of this one, as Routing shows.
	if rows, _, _ := usage.Ledger(usage.All, usage.Filter{Failed: true}); len(rows) != 2+b.n {
		t.Fatalf("failed filter leaves out the tries a fallback answered: %+v", rows)
	}
	if rows, _, _ := usage.Ledger(usage.All, usage.Filter{Retried: true}); len(rows) != 1 || rows[0].Provider != "c" {
		t.Fatalf("retried filter: %+v", rows)
	}

	// one provider, failing outright: one request, one failure
	fresh(t)
	x := &scripted{replies: []reply{{400, "application/json", `{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`}}}
	scriptedOn(t, "x", provider.Anthropic, x)
	code, body = sendTo(New(), "/v1/messages", `{"model":"x/m","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`)
	if code < 400 {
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

// A group member's 429 or 529 that billed nothing, and the member after
// it answering, leaves a row of its own on the Requests page: the try's
// status and the vendor's words, marked handed on, beside the answer's
// row. Before, only the Routing page showed it for a moment, and the
// Requests page had the answer's "2 tries" alone (Dazzle_sys on X: "弹了
// 几秒的429/529的错误然后我去请求页面翻没有看到相关记录"). The counts are
// the request's: one call, answered on a retry, no failure.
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
			if code != 200 || a.n == 0 || b.n != 1 {
				t.Fatalf("%d %s (a %d, b %d)", code, body, a.n, b.n)
			}
			route := s.trace.routes[len(s.trace.routes)-1]
			recs := usage.Load(time.Time{})
			n := len(recs)
			if n != a.n+1 || recs[n-1].Provider != "b" || recs[n-1].HandedOn || recs[n-1].Status != 200 || recs[n-1].Tries != len(route.Tries) {
				t.Fatalf("usage (a asked %d times): %+v", a.n, recs)
			}
			for _, r := range recs[:n-1] {
				if r.Provider != "a" || !r.HandedOn || r.Status != c.status || !strings.Contains(r.Error, c.said) || r.RouteID != route.ID || r.Input+r.Output != 0 {
					t.Fatalf("a's try: %+v", r)
				}
			}
			rows, sum, _ := usage.Ledger(usage.All, usage.Filter{})
			if len(rows) != n || sum.Calls != 1 || sum.Errors != 0 || sum.Retried != 1 || sum.CacheUnknownCalls != 0 {
				t.Fatalf("requests page: %d rows, %d calls, %d failed, %d retried, %d left out of the hit rate", len(rows), sum.Calls, sum.Errors, sum.Retried, sum.CacheUnknownCalls)
			}
			for _, r := range rows {
				if r.Provider == "a" && (!r.HandedOn || r.Status != c.status || !strings.Contains(r.Error, c.said)) {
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
