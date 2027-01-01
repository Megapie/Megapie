package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/budget"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

// A call of plan/m1 in these tests is 1,000 tokens in at $1 a million and
// 10,000 out at $10, when it doesn't ask for fewer: 11,000 tokens and
// $0.001 + $0.1 = $0.101.
const (
	burstCalls        = 30
	burstIn, burstOut = 1000, 10000
	burstCost         = 0.101
)

// burstGate keeps a vendor from answering before each of the requests sent at
// once is with it or turned away: none is settled while others still come.
type burstGate struct {
	left atomic.Int64
	open chan struct{}
}

func (g *burstGate) placed() {
	if g.left.Add(-1) == 0 {
		close(g.open)
	}
}

// burstUpstream serves plan/m1, and plan/small at a tenth of its price and
// less. at sends n requests at once, and says how many were served and the
// longest a refused one was told to wait, in seconds: for good when it is
// told not to come back.
func burstUpstream(t *testing.T) (at func(n int, call func() *httptest.ResponseRecorder) (served int, wait int)) {
	t.Helper()
	fresh(t)
	budget.Forget()
	freshRates(t)
	var now atomic.Pointer[burstGate]
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ask struct {
			Most int `json:"max_tokens"`
		}
		json.NewDecoder(r.Body).Decode(&ask)
		out := burstOut
		if ask.Most > 0 {
			out = min(out, ask.Most)
		}
		g := now.Load()
		g.placed()
		<-g.open
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`, burstIn, out)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "plan", Name: "Plan", Key: "sk-plan", Chat: up.URL + "/v1", Models: []string{"m1", "small"}}); err != nil {
		t.Fatal(err)
	}
	s := settings.Load()
	s.ModelPrices = map[string]settings.ModelPrice{
		"plan/m1":    {Input: new(1.0), Output: new(10.0), CacheRead: new(0.1), CacheWrite: new(0.0)},
		"plan/small": {Input: new(0.1), Output: new(0.4), CacheRead: new(0.0), CacheWrite: new(0.0)},
	}
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	return func(n int, call func() *httptest.ResponseRecorder) (int, int) {
		g := &burstGate{open: make(chan struct{})}
		g.left.Store(int64(n))
		now.Store(g)
		answers := make([]*httptest.ResponseRecorder, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				if answers[i] = call(); answers[i].Code != http.StatusOK {
					g.placed()
				}
			})
		}
		wg.Wait()
		served, wait := 0, 0
		for _, w := range answers {
			switch w.Code {
			case http.StatusOK:
				served++
			case http.StatusTooManyRequests:
				told, err := strconv.Atoi(w.Header().Get("Retry-After"))
				if err != nil {
					t.Errorf("refused without a time to come back: %v", w.Header())
				}
				if w.Header().Get("X-Should-Retry") == "false" {
					told = math.MaxInt
				}
				wait = max(wait, told)
			default:
				t.Errorf("%d %s", w.Code, w.Body)
			}
		}
		return served, wait
	}
}

// burstBody is a request for plan/m1 of 1,000 tokens, at four bytes each,
// with the fields of more.
func burstBody(more string) string {
	const said = `"content":""`
	body := `{"model":"plan/m1",` + more + `"messages":[{"role":"user",` + said + `}]}`
	return strings.Replace(body, said, `"content":"`+strings.Repeat("x", 4*burstIn-len(body))+`"`, 1)
}

func postTogether(h http.Handler, secret, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:5000"
	if secret != "" {
		r.Header.Set("Authorization", "Bearer "+secret)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// burstRows is n calls of model by the key id, at at, of burstIn tokens in
// and out out.
func burstRows(id string, at time.Time, model string, out, n int) {
	for i := range n {
		budget.Append(usage.Record{Time: at.Add(time.Duration(i) * time.Second), Provider: "plan", Model: model, Requested: "plan/" + model,
			Input: burstIn, Output: out, Status: http.StatusOK, CallerKeyID: id})
	}
}

// Requests sent at once overshoot a key's limit by about one call
// (docs/reference.md), whatever the window has to say of what they cost: it
// may have no call yet, or none of the model they ask for. 30 of them on a
// limit of $0.50 spend at most $0.601, and on one of 50,000 tokens use at
// most 61,000. One turned away for those under way alone is told to come
// back soon, not when the window ends, and is served once they are done and
// some of the limit is left.
func TestRequestsAtOnceKeepToTheLimit(t *testing.T) {
	money, tokens := access.Limit{Period: "day", Cost: 0.5}, access.Limit{Period: "day", Tokens: 50_000}
	yesterday := func(id string, now time.Time) { burstRows(id, now.AddDate(0, 0, -1), "m1", burstOut, 3) }
	for _, c := range []struct {
		name    string
		limit   access.Limit
		calls   func(id string, now time.Time) // the key's own, in the log
		body    string
		atLeast int // how many are let in
	}{
		{"nobody has called the model", money, nil, burstBody(""), 1},
		{"nobody has called the model, tokens", tokens, nil, burstBody(""), 1},
		// room for 0.5 / 0.101 = 4 calls, and 50,000 / 11,000 = 4
		{"the window has just begun", money, yesterday, burstBody(""), 4},
		{"the window has just begun, tokens", tokens, yesterday, burstBody(""), 4},
		{"the window's calls were of a cheaper model", money, func(id string, now time.Time) { burstRows(id, now, "small", 100, 40) }, burstBody(""), 1},
		{"the window's calls were short, tokens", tokens, func(id string, now time.Time) { burstRows(id, now, "small", 100, 10) }, burstBody(""), 1},
		// each wants 100 tokens at most: $0.001 + $0.001, all of them $0.06
		{"each asks for a short reply", money, nil, burstBody(`"max_tokens":100,`), burstCalls},
	} {
		t.Run(c.name, func(t *testing.T) {
			at := burstUpstream(t)
			now := pinLimitClock(t)
			keys, secrets := newCaller(t, "Busy")
			if c.calls != nil {
				c.calls(keys[0].ID, now)
			}
			setLimit(t, keys[0].ID, &c.limit)
			h := New().Handler()
			call := func() *httptest.ResponseRecorder { return postTogether(h, secrets[0], c.body) }
			served, wait := at(burstCalls, call)
			st := budget.Of(access.Key{ID: keys[0].ID, Limit: &c.limit}, now)
			if money := c.limit.Cost; money > 0 && st.Cost > money+burstCost+1e-9 {
				t.Errorf("%d of %d at once let in: $%.3f spent of $%.2f, a call being $%.3f", served, burstCalls, st.Cost, money, burstCost)
			}
			if tokens := c.limit.Tokens; tokens > 0 && st.Tokens > tokens+burstIn+burstOut {
				t.Errorf("%d of %d at once let in: %d tokens used of %d, a call being %d", served, burstCalls, st.Tokens, tokens, burstIn+burstOut)
			}
			if served < c.atLeast {
				t.Errorf("%d of %d let in, want %d at least", served, burstCalls, c.atLeast)
			}
			if st.Spent {
				return
			}
			if wait > 60 {
				t.Errorf("one turned away for those under way is told to wait %d seconds", wait)
			}
			if served, _ := at(1, call); served != 1 {
				t.Error("refused with some of the limit left and nothing under way")
			}
		})
	}
}

// A provider's budget is held as a key's limit is: 30 requests at once on
// one with $0.50 a day spend at most $0.601 there, or 61,000 tokens of
// 50,000, on a model nobody has called and on a day that has just begun.
func TestRequestsAtOnceKeepToTheProvidersBudget(t *testing.T) {
	const money, tokens = 0.5, 50_000
	for _, c := range []struct {
		name      string
		ofTokens  bool
		yesterday bool // the provider's calls were a day ago, else it has none
		atLeast   int
	}{
		{"nobody has called the model", false, false, 1},
		{"nobody has called the model, tokens", true, false, 1},
		{"the day has just begun", false, true, 4},
		{"the day has just begun, tokens", true, true, 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			at := burstUpstream(t)
			if c.yesterday {
				burstRows("", time.Now().Add(-24*time.Hour), "m1", burstOut, 3)
			}
			var err error
			if c.ofTokens {
				err = provider.SetTokenBudget("plan", "day", &provider.SpendCap{Tokens: tokens})
			} else {
				err = provider.SetBudget("plan", "day", &provider.SpendCap{USD: money})
			}
			if err != nil {
				t.Fatal(err)
			}
			h := New().Handler()
			call := func() *httptest.ResponseRecorder { return postTogether(h, "", burstBody("")) }
			began := time.Now()
			served, wait := at(burstCalls, call)
			use, err := usage.ProviderUsed("plan", began, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			if !c.ofTokens && use.USD > money+burstCost+1e-9 || c.ofTokens && use.Tokens(false) > tokens+burstIn+burstOut {
				t.Errorf("%d of %d at once let in: $%.3f and %d tokens, a call being $%.3f and %d", served, burstCalls, use.USD, use.Tokens(false), burstCost, burstIn+burstOut)
			}
			if served < c.atLeast {
				t.Errorf("%d of %d let in, want %d at least", served, burstCalls, c.atLeast)
			}
			if !c.ofTokens && use.USD >= money || c.ofTokens && use.Tokens(false) >= tokens {
				return // spent
			}
			if wait > 60 {
				t.Errorf("one turned away for those under way is told to wait %d seconds", wait)
			}
			if served, _ := at(1, call); served != 1 {
				t.Error("refused with some of the budget left and nothing under way")
			}
		})
	}
}

// A realtime session holds what it may come to for as long as it lasts,
// more than all of a small limit here. It is closed once its key's limit is
// spent, not for what it holds itself while the key has spent nothing.
func TestRealtimeSessionOutlastsItsOwnHold(t *testing.T) {
	_, _, ts := rtServe(t)
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	budget.Forget()
	pinLimitClock(t)
	was := realtimeKeyCheck
	realtimeKeyCheck = 5 * time.Millisecond
	t.Cleanup(func() { realtimeKeyCheck = was })
	keys, secrets := newCaller(t, "Capped")
	setLimit(t, keys[0].ID, &access.Limit{Period: "day", Tokens: 50})
	c, resp, err := rtDial(t, ts, "/v1/realtime?model=plan/qwen-audio-3.0-realtime-plus",
		http.Header{"X-Test-Remote": {"192.168.1.9:5000"}, "Authorization": {"Bearer " + secrets[0]}})
	if err != nil {
		t.Fatalf("a key with its limit unspent: %v %v", err, resp)
	}
	time.Sleep(20 * realtimeKeyCheck) // looked at many times over
	rtSend(t, c, websocket.MessageText, `{"type":"response.create"}`)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for {
		_, b, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("closed before it was answered, its key having spent nothing: %v", err)
		}
		if strings.Contains(string(b), `"response.done"`) {
			return
		}
	}
}
