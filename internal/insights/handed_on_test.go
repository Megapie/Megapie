package insights

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/budget"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// A try that broke off after its vendor billed the prompt, and handed its
// request on, counts for its tokens and its cost, on Load as on the Usage
// page and in the key's limit, and is no request of its own. At $3 a million
// in and $15 out, the try of 100,000 in is $0.30 and the answer of 100,000 in
// and 10,000 out $0.30 + $0.15: 200,000 in and $0.75 for one request.
func TestTriesHandedOnCountForWhatTheyWereBilled(t *testing.T) {
	isolated(t)
	put(t, catalog.CachePath(), `{"anthropic":{"id":"anthropic","models":{"claude-s":{"id":"claude-s","cost":{"input":3,"output":15,"cache_read":0.3,"cache_write":3.75}}}}}`)
	catalog.Reset()
	budget.Forget()
	t.Cleanup(func() { catalog.Reset(); budget.Forget() })
	put(t, provider.Path(), `{"providers":[{"id":"relay","name":"Relay","anthropic":"http://127.0.0.1:8896","key":"k","models":["claude-s"]}]}`)
	if _, err := access.Update("add-key", access.Change{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	keys, err := access.List()
	if err != nil {
		t.Fatal(err)
	}
	alice := keys[0].ID
	if _, err := access.Update("limit-key", access.Change{Key: alice, Limit: &access.Limit{Period: "total", Cost: 10}}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	call := func(after time.Duration, r usage.Record) {
		r.Time, r.RouteID, r.Session, r.Agent = now.Add(after), 7, "s1", "claude"
		r.Provider, r.Model, r.Requested, r.CallerKeyID, r.CallerKeyName = "relay", "claude-s", "relay/claude-s", alice, "alice"
		usage.Append(r)
	}
	call(1*time.Millisecond, usage.Record{HandedOn: true, Status: http.StatusBadGateway, Error: "the stream broke off", Input: 100_000})
	call(2*time.Millisecond, usage.Record{HandedOn: true, Status: http.StatusTooManyRequests, Error: "busy"}) // nothing billed
	call(0, usage.Record{Status: http.StatusOK, Tries: 3, Input: 100_000, Output: 10_000})                    // timed from its request's start

	page := usage.LedgerOf(usage.All, usage.Filter{}).Sum
	if page.Calls != 1 || page.Input != 200_000 || math.Abs(page.Cost-0.75) > 1e-9 {
		t.Fatalf("the Usage page: %d calls, %d in, $%.2f", page.Calls, page.Input, page.Cost)
	}
	read := func(q url.Values) report {
		t.Helper()
		q["endpoint"], q["period"] = []string{"http://127.0.0.1:8896"}, []string{"30d"}
		var s Reader
		v, err := s.Read(t.Context(), nil, "usage:report", q, false)
		if err != nil {
			t.Fatal(err)
		}
		return v.(report)
	}
	want := func(what string, got totals) {
		t.Helper()
		if got.Calls != 1 || got.Failed != 0 || got.Unknown != 0 || got.Input != 200_000 || got.Output != 10_000 || math.Abs(got.Cost-0.75) > 1e-9 {
			t.Errorf("%s: %d requests, %d failed, %d unpriced, %d in, %d out, $%.2f; want 1, 0, 0, 200000, 10000, $0.75", what, got.Calls, got.Failed, got.Unknown, got.Input, got.Output, got.Cost)
		}
	}

	v := read(url.Values{"view": {"members"}})
	want("all members", v.totals)
	if len(v.Members) != 1 {
		t.Fatalf("%d members", len(v.Members))
	}
	m := v.Members[0]
	want("alice", m.totals)
	if used := m.Limits[0].Cost; math.Abs(used-m.Cost) > 1e-9 {
		t.Errorf("alice's cost is $%.2f, and her limit in the same answer has $%.2f used", m.Cost, used)
	}
	var days float64
	for _, d := range m.Days {
		days += d
	}
	var drawn [3]float64
	for _, p := range v.Points {
		for i, n := range p.By[alice] {
			drawn[i] += n
		}
	}
	if math.Abs(days-0.75) > 1e-9 || math.Abs(v.ShareTotal-0.75) > 1e-9 || math.Abs(drawn[0]-0.75) > 1e-9 || drawn[1] != 210_000 || drawn[2] != 1 {
		t.Errorf("alice's days come to $%.2f, everyone's share to $%.2f and the chart to %v; want $0.75, $0.75 and [0.75 210000 1]", days, v.ShareTotal, drawn)
	}

	v = read(url.Values{"view": {"sessions"}})
	want("all sessions", v.totals)
	if len(v.Sessions) != 1 {
		t.Fatalf("%d sessions", len(v.Sessions))
	}
	want("the session", v.Sessions[0].totals)
	if s := v.Sessions[0]; len(s.Bars) != 1 || s.From != 100_000 || s.To != 100_000 {
		t.Errorf("the session of one request of 100,000 tokens is drawn as %v, from %d to %d", s.Bars, s.From, s.To)
	}

	v = read(url.Values{"view": {"requests"}})
	want("all requests", v.totals)
	if v.Count != 1 || len(v.Rows) != 1 || v.Rows[0].Failed {
		t.Errorf("%d requests listed, %d of them on the page; want the one that was answered", v.Count, len(v.Rows))
	}
	if v = read(url.Values{"view": {"requests"}, "errors": {"1"}}); v.Count != 0 || v.Bad != 0 {
		t.Errorf("%d failed requests, %d listed, of one that was answered", v.Bad, v.Count)
	}

	var s Reader
	got, err := s.Read(t.Context(), nil, "usage:valuation", url.Values{"endpoint": {"http://127.0.0.1:8896"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	var valued float64
	for _, c := range got.([]*charge) {
		valued += c.USD
	}
	if math.Abs(valued-0.75) > 1e-9 {
		t.Errorf("valued at $%.2f, want $0.75", valued)
	}
}

// A server that billed a try another one answered shows its cost and no
// request.
func TestTryAnsweredElsewhere(t *testing.T) {
	now := time.Now()
	nodes := group([]provider.Provider{{ID: "here", Chat: "http://127.0.0.1:8896/v1"}})
	at := func(usage.Record) (float64, bool) { return 0.3, true }
	rows := []request{
		summarize(usage.Record{Time: now, Provider: "here", Model: "m", Session: "s", HandedOn: true, Status: 502, Error: "broke off", Input: 100_000}, at),
		summarize(usage.Record{Time: now, Provider: "elsewhere", Model: "m", Session: "s", Tries: 2, Status: 200, Input: 100_000}, at),
	}
	out := aggregate(rows, nodes, nil, url.Values{"view": {"sessions"}}, now)
	if len(out.Sessions) != 1 || out.Sessions[0].Calls != 0 || out.Sessions[0].Cost != 0.3 || out.Calls != 0 || out.Cost != 0.3 {
		t.Fatalf("%d sessions of %d requests, $%.2f; want one of none, $0.30", len(out.Sessions), out.Calls, out.Cost)
	}
	if b, _ := json.Marshal(out.Sessions[0]); !strings.Contains(string(b), `"bars":[]`) {
		t.Errorf("a page draws the session's bars from %s", b)
	}
}
