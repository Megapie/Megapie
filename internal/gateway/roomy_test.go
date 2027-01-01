package gateway

import (
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// roomyMember saves a provider id serving model m on s, its window
// window tokens (0: not known).
func roomyMember(t *testing.T, id string, window int, s *scripted) {
	t.Helper()
	up := httptest.NewServer(s)
	t.Cleanup(up.Close)
	p := provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k", Chat: up.URL + "/v1", Models: []string{"m"}}
	if window > 0 {
		p.Contexts = map[string]int{"m": window}
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
}

func TestMemberTooSmallIsNotAsked(t *testing.T) {
	fresh(t)
	// the free member refuses a request past its window the way some
	// vendors do, without saying it is too long
	unsaid := `{"error":{"message":"Invalid request parameters"}}`
	free := &scripted{replies: []reply{{400, "", unsaid}}}
	paid := &scripted{replies: []reply{{200, "", chatOK}}}
	roomyMember(t, "free", 2000, free)
	roomyMember(t, "paid", 10000, paid)
	orderedTestGroup(t, "m", "free/m", "paid/m")
	s := New()
	past := strings.Repeat("word ", 1760) // about 2200 tokens as estimated
	code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"`+past+`"}]}`)
	r := lastRoute(s)
	if code != 200 || !strings.Contains(body, "hello") || free.n != 0 || paid.n != 1 {
		t.Fatalf("past the free member's window: %d %s (free %d, paid %d)", code, body, free.n, paid.n)
	}
	if len(r.Tries) != 1 || r.Tries[0].ID != "paid" {
		t.Fatalf("tries %+v", r.Tries)
	}
	if slices.ContainsFunc(r.Order, func(w Weighed) bool { return w.Provider == "free" }) {
		t.Fatalf("the free member is still in the order: %+v", r.Order)
	}
	// but the trace keeps it as left out, with the window it lacked, so
	// the Routing page keeps its row and says why (#3749)
	if i := slices.IndexFunc(r.Left, func(w Weighed) bool { return w.Provider == "free" }); i < 0 || r.Left[i].Window != 2000 {
		t.Fatalf("the free member isn't left out with its window: %+v", r.Left)
	}

	// a request it holds goes to it, first
	free.replies = []reply{{200, "", chatOK}}
	free.n, paid.n = 0, 0
	code, body = postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || free.n != 1 || paid.n != 0 {
		t.Fatalf("within the window: %d %s (free %d, paid %d)", code, body, free.n, paid.n)
	}
}

func TestMemberTooSmallStaysOutOnFailure(t *testing.T) {
	fresh(t)
	wide := &scripted{replies: []reply{
		{401, "", `{"error":{"message":"Invalid API key"}}`},
		{429, "", `{"error":{"code":"insufficient_quota","message":"You exceeded your current quota"}}`},
		{400, "", `{"error":{"message":"Invalid request parameters"}}`},
		{503, "", `{"error":{"type":"server_error","message":"first member unavailable"}}`},
	}}
	other := &scripted{replies: []reply{{502, "", `{"error":{"message":"second member unavailable"}}`}}}
	narrow := &scripted{replies: []reply{{400, "", `{"error":{"code":"context_length_exceeded"}}`}}}
	roomyMember(t, "wide", 40000, wide)
	roomyMember(t, "other", 40000, other)
	roomyMember(t, "narrow", 8000, narrow)
	orderedTestGroup(t, "m", "wide/m", "narrow/m", "other/m")
	s := New()
	past := strings.Repeat("word ", 7000)
	for i, want := range wide.replies {
		code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"`+past+`"}]}`)
		if code != want.code || body != want.body || wide.n != i+1 || other.n != 0 || narrow.n != 0 {
			t.Fatalf("wanted %d, got %d %s (wide %d, other %d, narrow %d)", want.code, code, body, wide.n, other.n, narrow.n)
		}
		r := lastRoute(s)
		if len(r.Tries) != 1 || r.Tries[0].ID != "wide" || r.Tries[0].Rest != nil || len(r.Left) != 1 || r.Left[0].Provider != "narrow" || r.Left[0].Window != 8000 {
			t.Fatalf("tries %+v, left %+v", r.Tries, r.Left)
		}
	}
}

// A conversation that began on the free member, and is kept there by
// affinity, moves once it has grown past that member's window.
func TestConversationOutgrowingItsMemberMoves(t *testing.T) {
	fresh(t)
	free := &scripted{replies: []reply{{200, "", chatOK}}}
	paid := &scripted{replies: []reply{{200, "", chatOK}}}
	roomyMember(t, "free", 2000, free)
	roomyMember(t, "paid", 10000, paid)
	orderedTestGroup(t, "m", "free/m", "paid/m")
	s := New()
	if code, body := postAs(t, s, "conv", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`); code != 200 || free.n != 1 {
		t.Fatalf("first turn: %d %s (free %d)", code, body, free.n)
	}
	big := strings.Repeat("word ", 2400)
	code, body := postAs(t, s, "conv", `{"model":"auto/m","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"hello"},{"role":"user","content":"`+big+`"}]}`)
	if code != 200 || free.n != 1 || paid.n != 1 {
		t.Fatalf("grown: %d %s (free %d, paid %d)", code, body, free.n, paid.n)
	}
}

// What the check leaves alone: a member whose window isn't known, a
// request no member holds (the first is asked, and the agent told it
// overflowed, to compact), and one whose size can't be estimated.
func TestRoomyLeavesWhatItCantJudge(t *testing.T) {
	fresh(t)
	over := `{"error":{"message":"This model's maximum context length is 2000 tokens","code":"context_length_exceeded"}}`
	unknown := &scripted{replies: []reply{{200, "", chatOK}}}
	small := &scripted{replies: []reply{{400, "", over}}}
	smaller := &scripted{replies: []reply{{400, "", over}}}
	roomyMember(t, "unknown", 0, unknown)
	roomyMember(t, "small", 2000, small)
	roomyMember(t, "smaller", 1500, smaller)
	orderedTestGroup(t, "m", "unknown/m", "small/m")
	s := New()
	big := strings.Repeat("word ", 2400)
	code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"`+big+`"}]}`)
	if code != 200 || unknown.n != 1 || small.n != 0 {
		t.Fatalf("window not known: %d %s (unknown %d, small %d)", code, body, unknown.n, small.n)
	}
	orderedTestGroup(t, "m", "small/m", "smaller/m")
	code, body = postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"`+big+`"}]}`)
	if code != 400 || !strings.Contains(body, "context_length_exceeded") || small.n != 1 || smaller.n != 0 {
		t.Fatalf("no member holds it: %d %s (small %d, smaller %d)", code, body, small.n, smaller.n)
	}

	// a body that doesn't parse is no estimate: every candidate is left
	cs := []candidate{
		{p: provider.Provider{ID: "small", Contexts: map[string]int{"m": 2000}}, model: "m", rest: "small"},
		{p: provider.Provider{ID: "big", Contexts: map[string]int{"m": 10000}}, model: "m", rest: "big"},
	}
	pl := planned{order: []Weighed{{ID: "small"}, {ID: "big"}}}
	got, gotPl, outW := roomy(cs, pl, provider.Chat, []byte(`{"messages":[`+strings.Repeat(`"word `, 4000)))
	if len(got) != 2 || len(gotPl.order) != 2 || outW != nil {
		t.Fatalf("unparsed: %d candidates, order %+v", len(got), gotPl.order)
	}
	got, gotPl, outW = roomy(cs, pl, provider.Chat, []byte(`{"model":"g","messages":[{"role":"user","content":"`+big+`"}]}`))
	if len(got) != 1 || got[0].rest != "big" || len(gotPl.order) != 1 || gotPl.order[0].ID != "big" {
		t.Fatalf("parsed: %+v, order %+v", got, gotPl.order)
	}
	if len(outW) != 1 || outW[0].ID != "small" || outW[0].Window != 2000 {
		t.Fatalf("left out: %+v", outW)
	}
}
