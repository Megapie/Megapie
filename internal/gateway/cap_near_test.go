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
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/provider/providertest"
	"github.com/yetone/magpie/internal/usage"
)

// nearCapBackend is a ChatGPT backend for the near-cap tests: each
// account's five hours read at used[acct] by /wham/usage, every turn held
// until open is closed. A turn's reply says the account is at heard[acct]
// (its codex.rate_limits event), or nothing of it when heard has none; once
// a turn has ended, /wham/usage says after[acct] when it has one.
type nearCapBackend struct {
	mu          sync.Mutex
	used, after map[string]float64
	heard       map[string]float64
	tried       []string
	ended       int
	open        chan struct{}
	five, week  int64
}

func newNearCapBackend(t *testing.T, used, heard, after map[string]float64) *nearCapBackend {
	t.Helper()
	now := time.Now()
	b := &nearCapBackend{used: used, heard: heard, after: after, open: make(chan struct{}),
		five: now.Add(2 * time.Hour).Unix(), week: now.Add(4 * 24 * time.Hour).Unix()}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		acct := r.Header.Get("chatgpt-account-id")
		switch r.URL.Path {
		case "/backend-api/codex/responses":
			io.ReadAll(r.Body)
			b.mu.Lock()
			b.tried = append(b.tried, acct)
			b.mu.Unlock()
			select {
			case <-b.open:
			case <-r.Context().Done():
				return
			}
			var lines []string
			if n, ok := b.heard[acct]; ok {
				lines = append(lines, `event: codex.rate_limits`+"\n"+`data: {"type":"codex.rate_limits","plan_type":"plus","rate_limits":{"allowed":true,"limit_reached":false,"primary":{"used_percent":`+jsonFloat(n)+`,"window_minutes":300,"reset_at":`+jsonInt(b.five)+`},"secondary":{"used_percent":10,"window_minutes":10080,"reset_at":`+jsonInt(b.week)+`}},"credits":null,"metered_limit_name":null,"limit_name":null}`)
			}
			lines = append(lines,
				`data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
				`data: {"type":"response.output_text.delta","delta":"pong"}`,
				`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`)
			io.WriteString(w, sse(lines...))
			b.mu.Lock()
			b.ended++
			b.mu.Unlock()
		case "/backend-api/wham/usage":
			b.mu.Lock()
			used := b.used[acct]
			if n, ok := b.after[acct]; ok && b.ended > 0 {
				used = n
			}
			b.mu.Unlock()
			json.NewEncoder(w).Encode(map[string]any{"plan_type": "plus",
				"rate_limit": map[string]any{"allowed": true,
					"primary_window":   map[string]any{"used_percent": used, "limit_window_seconds": 18000, "reset_at": b.five},
					"secondary_window": map[string]any{"used_percent": 10, "limit_window_seconds": 604800, "reset_at": b.week}}})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(up.Close)
	codexBaseIs(t, up.URL+"/backend-api/codex")
	t.Cleanup(func() {
		select {
		case <-b.open:
		default:
			close(b.open)
		}
	})
	return b
}

func jsonFloat(n float64) string {
	bs, _ := json.Marshal(n)
	return string(bs)
}

func (b *nearCapBackend) sent() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.tried...)
}

// nearCapAccounts, Codex's accounts signed in (me@example.com, and the
// spares) and the fake backend up, routes them in order, caps me at capAt
// and reads every one from the backend, waiting for me's reading to be
// want.
func nearCapAccounts(t *testing.T, capAt float64, want float64, spares ...string) {
	t.Helper()
	old := allowances
	allowances = provider.Allowances
	t.Cleanup(func() { allowances = old })
	if err := provider.SetRouting("codex", provider.Ordered); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetAccountCap("codex", "me@example.com", capAt); err != nil {
		t.Fatal(err)
	}
	users := append([]string{"me@example.com"}, spares...)
	// a reading begun now, not one an earlier test left that already
	// says want: the reading out would land after this test's reply was
	// heard and put its account back under its cap
	readNearCapUsage(t, users...)
	t.Cleanup(func() {
		for _, u := range users {
			provider.StaleAllowance("codex", u)
		}
	})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		n, _ := provider.Allowances("codex")["me@example.com"].For("gpt-5.5", time.Now())
		if n == want {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never read: %v%%", n)
		}
	}
}

// readNearCapUsage waits for the reading to finish rather than giving a busy
// full-suite run five seconds to finish it. The backend read and its waiting
// callers are bounded by their own states, and the test runner still bounds a
// genuinely stuck test.
func readNearCapUsage(t *testing.T, users ...string) {
	t.Helper()
	if !readUsageNow(t.Context(), "codex", users...) {
		t.Fatal("never read")
	}
}

type nearReply struct {
	code int
	body string
}

// postAtOnce sends n turns at once, each in its own goroutine.
func postAtOnce(t *testing.T, srv *Server, n int) chan nearReply {
	out := make(chan nearReply, n)
	for range n {
		go func() {
			code, body := resetPost(t, srv)
			out <- nearReply{code, body}
		}()
	}
	return out
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

// dyzdyz010 on Discord: an account capped at 90% was used to 100%. Every
// turn sent at once to an account a point under its cap was planned on the
// same reading, so each went to it, and the account went as far past its
// cap as they took between them. Within nearCapPoints of a cap an
// account takes one turn at a time: the others go to the next account.
func TestNearCapTakesOneTurnAtATime(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	b := newNearCapBackend(t, map[string]float64{"acct-1": 89, "acct-2": 20},
		map[string]float64{"acct-1": 92, "acct-2": 21}, nil)
	nearCapAccounts(t, 90, 89, "spare@example.com")
	srv := New()
	const n = 4
	replies := postAtOnce(t, srv, n)
	// every turn is at the vendor, before any is answered: each was
	// routed on the reading of 89%
	waitFor(t, "every turn sent", func() bool { return len(b.sent()) == n })
	close(b.open)
	for range n {
		if r := <-replies; r.code != 200 || !strings.Contains(r.body, "pong") {
			t.Fatalf("%d %s", r.code, r.body)
		}
	}
	got := map[string]int{}
	for _, a := range b.sent() {
		got[a]++
	}
	if got["acct-1"] != 1 || got["acct-2"] != n-1 {
		t.Fatalf("sent %v; want one turn to the account near its cap, the rest to the other", got)
	}
}

// A reply tells the usage as its turn begins (89%), without the turn
// itself: once that turn has come back, the turn waiting after it is held
// by the usage read again (92%), not sent on what the reply said
// (yalifesign on X: capped at 90%, used to 100%).
func TestNearCapReadsAgainAfterATurnCameBack(t *testing.T) {
	codexSignedIn(t)
	b := newNearCapBackend(t, map[string]float64{"acct-1": 88}, map[string]float64{"acct-1": 89}, map[string]float64{"acct-1": 92})
	nearCapAccounts(t, 90, 88)
	srv := New()
	replies := postAtOnce(t, srv, 2)
	waitFor(t, "one turn sent, one waiting", func() bool { return len(b.sent()) == 1 && srv.nearCap.waiting() == 1 })
	close(b.open)
	codes := map[int]int{}
	for range 2 {
		codes[(<-replies).code]++
	}
	if codes[200] != 1 || codes[429] != 1 || len(b.sent()) != 1 {
		t.Fatalf("codes %v, sent %v; want one answered, one held by the usage read after it", codes, b.sent())
	}
}

// A turn sent while the account was far from its cap is still out when
// the account comes near it: the next turn waits for it to come back and
// is held by the usage read then (92%), not sent beside it on the reading
// that said 88% (yalifesign on X: five sessions at once, used to 100%).
func TestNearCapWaitsForTurnsAlreadyOut(t *testing.T) {
	codexSignedIn(t)
	b := newNearCapBackend(t, map[string]float64{"acct-1": 80}, nil, map[string]float64{"acct-1": 92})
	nearCapAccounts(t, 90, 80)
	srv := New()
	first := postAtOnce(t, srv, 1)
	waitFor(t, "the first turn sent", func() bool { return len(b.sent()) == 1 })
	// read again while it is out: near the cap now
	b.mu.Lock()
	b.used["acct-1"] = 88
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	provider.ReadUsageNow(ctx, "codex", "me@example.com")
	waitFor(t, "read at 88%", func() bool {
		n, _ := provider.Allowances("codex")["me@example.com"].For("gpt-5.5", time.Now())
		return n == 88
	})
	second := postAtOnce(t, srv, 1)
	waitFor(t, "the second sent or waiting", func() bool { return len(b.sent()) == 2 || srv.lanes.idling() == 1 })
	close(b.open)
	if r := <-first; r.code != 200 {
		t.Fatalf("first: %d %s", r.code, r.body)
	}
	if r := <-second; r.code != 429 || len(b.sent()) != 1 {
		t.Fatalf("second: %d, sent %v; want it held at the cap once the first came back", r.code, b.sent())
	}
}

// The account near its cap the only one: a turn waits for the one before
// it, and is then held by what is known once that one has ended (92%, as
// its reply and the usage read again after it say), not sent past the cap
// on the old reading.
func TestNearCapWaitsThenHolds(t *testing.T) {
	codexSignedIn(t)
	b := newNearCapBackend(t, map[string]float64{"acct-1": 89}, map[string]float64{"acct-1": 92}, map[string]float64{"acct-1": 92})
	nearCapAccounts(t, 90, 89)
	srv := New()
	replies := postAtOnce(t, srv, 2)
	waitFor(t, "one turn sent, one waiting", func() bool { return len(b.sent()) == 1 && srv.nearCap.waiting() == 1 })
	close(b.open)
	codes := map[int]int{}
	var held string
	for range 2 {
		r := <-replies
		codes[r.code]++
		if r.code == 429 {
			held = r.body
		}
	}
	if codes[200] != 1 || codes[429] != 1 || len(b.sent()) != 1 {
		t.Fatalf("codes %v, sent %v; want one answered, one held at the cap", codes, b.sent())
	}
	if !strings.Contains(held, "usage cap") {
		t.Fatalf("held as %s", held)
	}
}

// A reply that tells nothing of the account's usage: the turn that waited
// for it reads the usage again before it goes, and is held at the cap the
// reading says it has reached.
func TestNearCapReadsAgainAfterASilentReply(t *testing.T) {
	codexSignedIn(t)
	b := newNearCapBackend(t, map[string]float64{"acct-1": 89}, nil, map[string]float64{"acct-1": 93})
	nearCapAccounts(t, 90, 89)
	srv := New()
	replies := postAtOnce(t, srv, 2)
	waitFor(t, "one turn sent, one waiting", func() bool { return len(b.sent()) == 1 && srv.nearCap.waiting() == 1 })
	close(b.open)
	codes := map[int]int{}
	for range 2 {
		codes[(<-replies).code]++
	}
	if codes[200] != 1 || codes[429] != 1 || len(b.sent()) != 1 {
		t.Fatalf("codes %v, sent %v; want the second read again and held", codes, b.sent())
	}
}

// Under its cap by more than nearCapPoints, turns go at once, together.
func TestFarFromCapTurnsGoTogether(t *testing.T) {
	codexSignedIn(t)
	b := newNearCapBackend(t, map[string]float64{"acct-1": 50}, map[string]float64{"acct-1": 51}, nil)
	nearCapAccounts(t, 90, 50)
	srv := New()
	replies := postAtOnce(t, srv, 3)
	waitFor(t, "every turn sent", func() bool { return len(b.sent()) == 3 })
	close(b.open)
	for range 3 {
		if r := <-replies; r.code != 200 {
			t.Fatalf("%d %s", r.code, r.body)
		}
	}
}

// dyzdyz010's own case: Claude Code accounts, each capped at 90% of its
// five hours, Stop at the caps on. Turns sent together while the first
// account is a point under its cap: one goes to it, the other to the
// second account, not both past the first's cap on one reading.
func TestNearCapClaudeAccountsTakeOneTurnEach(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "gate")
	log := claudeSubscriptionFirstSays(t, `    while [ ! -f `+gate+` ]; do sleep 0.05; done
    echo '{"type":"stream_event","event":{"type":"message_start","message":{"id":"m","model":"claude-sonnet-5","usage":{"input_tokens":1}}}}'
    echo '{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pong"}}}'
    echo '{"type":"stream_event","event":{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}}'
    echo '{"type":"stream_event","event":{"type":"message_stop"}}'
    echo '{"type":"result","subtype":"success","is_error":false,"result":"pong"}'
`)
	t.Cleanup(func() { os.WriteFile(gate, nil, 0o600) })
	old := allowances
	allowances = provider.Allowances
	t.Cleanup(func() { allowances = old })
	if err := provider.SetRouting("claude", provider.Ordered); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"me@example.com", "spare@example.com"} {
		if err := provider.SetAccountCap("claude", u, 90); err != nil {
			t.Fatal(err)
		}
	}
	five, week := time.Now().Add(2*time.Hour).Unix(), time.Now().Add(4*24*time.Hour).Unix()
	provider.NoteClaudeLimits("me@example.com", []provider.ClaudeLimit{{Kind: "five_hour", Used: 0.89, ResetsAt: five}, {Kind: "seven_day", Used: 0.1, ResetsAt: week}})
	provider.NoteClaudeLimits("spare@example.com", []provider.ClaudeLimit{{Kind: "five_hour", Used: 0.2, ResetsAt: five}, {Kind: "seven_day", Used: 0.1, ResetsAt: week}})
	t.Cleanup(func() {
		provider.StaleAllowance("claude", "me@example.com")
		provider.StaleAllowance("claude", "spare@example.com")
	})
	if n, _ := provider.Allowances("claude")["me@example.com"].For("claude-sonnet-5", time.Now()); n != 89 {
		t.Fatalf("read at %v%%", n)
	}
	s := New()
	t.Cleanup(s.subscription.abortAll)
	out := make(chan nearReply, 2)
	for i := range 2 {
		go func() {
			code, body := sendTo(s, "/v1/messages", `{"model":"claude/claude-sonnet-5","max_tokens":50,"stream":true,"messages":[{"role":"user","content":"ping `+strconv.Itoa(i)+`"}]}`)
			out <- nearReply{code, body}
		}()
	}
	// a Claude Code run on each account the turns went to: the account
	// near its cap may have a run started ahead for its next turn too
	waitFor(t, "a run on each account", func() bool {
		b, _ := os.ReadFile(log)
		return strings.Contains(string(b), "own") && strings.Contains(string(b), "tok-spare")
	})
	os.WriteFile(gate, nil, 0o600)
	for range 2 {
		if r := <-out; r.code != 200 || !strings.Contains(r.body, "pong") {
			t.Fatalf("%d %s", r.code, r.body)
		}
	}
	var got []string
	s.trace.mu.Lock()
	for _, r := range s.trace.routes {
		for _, try := range r.Tries {
			got = append(got, try.ID)
		}
	}
	s.trace.mu.Unlock()
	slices.Sort(got)
	if strings.Join(got, ",") != "claude,claude@spare@example.com" {
		t.Fatalf("tried %v; want one turn on the account near its cap, one on the spare", got)
	}
}

// A turn that waits for the one before it on an account near its cap has
// no try yet, and its row said "routing" till that one ended (tmr11235 on
// X, v0.1.3852): its route says queued, and the wait is one magpie knows
// of, so the watch on a request with no route doesn't end it as unknown.
func TestNearCapWaitSaysQueued(t *testing.T) {
	codexSignedIn(t)
	b := newNearCapBackend(t, map[string]float64{"acct-1": 89}, map[string]float64{"acct-1": 89}, nil)
	nearCapAccounts(t, 90, 89)
	srv := New()
	replies := postAtOnce(t, srv, 2)
	waitFor(t, "one turn sent, one waiting", func() bool { return len(b.sent()) == 1 && srv.nearCap.waiting() == 1 })
	queued := func() (n int) {
		for _, r := range srv.Trace(context.Background(), 0, 0).Routes {
			if r.Phase == phaseQueue && len(r.Tries) == 0 {
				n++
			}
		}
		return
	}
	waitFor(t, "the waiting turn's route says queued", func() bool { return queued() == 1 })
	if !slices.ContainsFunc(srv.Active(), func(a Active) bool { return a.Phase == phaseQueue }) {
		t.Fatalf("active %v; want one queued", srv.Active())
	}
	close(b.open)
	for range 2 {
		<-replies
	}
	waitFor(t, "no route says queued once it ended", func() bool { return queued() == 0 })
	for _, r := range srv.Trace(context.Background(), 0, 0).Routes {
		if r.Phase != "" {
			t.Fatalf("route %d still says %q", r.ID, r.Phase)
		}
	}
}

// jacpty on GitHub (#10763, v0.1.6677): a turn that waited for the one
// before it on an account near its usage cap had the wait in its record's
// own time, and neither the record nor its try row said queued, so a long
// wait read as magpie being slow. The wait is the try's queue, as a lane's
// is: the record keeps it as queued_ms, the try row as queued, and own has
// none of it.
func TestNearCapWaitIsTheTrysQueue(t *testing.T) {
	codexSignedIn(t)
	b := newNearCapBackend(t, map[string]float64{"acct-1": 89}, map[string]float64{"acct-1": 89}, nil)
	nearCapAccounts(t, 90, 89)
	srv := New()
	replies := postAtOnce(t, srv, 2)
	waitFor(t, "one turn sent, one waiting", func() bool { return len(b.sent()) == 1 && srv.nearCap.waiting() == 1 })
	// the wait to record, well past a busy machine's noise (#2153)
	time.Sleep(400 * time.Millisecond)
	close(b.open)
	for range 2 {
		if r := <-replies; r.code != 200 || !strings.Contains(r.body, "pong") {
			t.Fatalf("%d %s", r.code, r.body)
		}
	}
	// the waiting turn's try row says queued
	waitFor(t, "a try row says queued", func() bool {
		for _, r := range srv.Trace(context.Background(), 0, 0).Routes {
			if len(r.Tries) == 1 && r.Tries[0].Done && r.Tries[0].Queued > 0 {
				if a := r.Tries[0]; a.Millis < a.Queued || a.TTFT < a.Queued {
					t.Fatalf("waited %d ms but got the first token at %d ms and finished at %d ms", a.Queued, a.TTFT, a.Millis)
				}
				return true
			}
		}
		return false
	})
	// its record keeps the wait as queued_ms, with none of it in own
	var sayQueued bool
	for _, rec := range usage.Load(time.Time{}) {
		if rec.Queued > 0 {
			sayQueued = true
			if rec.Own >= rec.Queued {
				t.Fatalf("record: own %d ms, queued %d ms; the wait for the account's turn is not own's", rec.Own, rec.Queued)
			}
		}
	}
	if !sayQueued {
		t.Fatalf("no record says queued_ms (%d records); the wait for the account's turn went into own", len(usage.Load(time.Time{})))
	}
}

// tmr11235 on X: one Codex account at 95% of its window, no cap and no
// concurrency set, and its requests queued. Only credits turned off held it
// (at 100%), a limit the user never set on usage, and with no other account
// to go to the turns wait for nothing but each other: they go out together.
func TestNearCapOnlyCreditsOffOneAccountSendsAtOnce(t *testing.T) {
	codexSignedIn(t)
	b := newNearCapBackend(t, map[string]float64{"acct-1": 95}, map[string]float64{"acct-1": 95}, nil)
	nearCapAccounts(t, 0, 95)
	if err := providertest.SetCodexCredits("me@example.com", false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { providertest.SetCodexCredits("me@example.com", true) })
	srv := New()
	replies := postAtOnce(t, srv, 2)
	waitFor(t, "both turns out at the vendor at once", func() bool { return len(b.sent()) == 2 })
	if n := srv.nearCap.waiting(); n != 0 {
		t.Fatalf("%d turns waiting for a turn; want none", n)
	}
	close(b.open)
	for range 2 {
		if r := <-replies; r.code != 200 {
			t.Fatalf("status %d: %s", r.code, r.body)
		}
	}
}

// A turn near its cap reads the usage again and counts the turns come
// back as in that reading (readThrough). Another session's check reads the
// usage and then the turns in it: counted between the two, the check
// paired the usage from before the read with the turns it has, saw room
// that wasn't there, and an eighth four-point turn went in at 88% of a
// 90% cap, to 92% (#9237). The check is held here once it has read the
// usage: the turns are counted only after it.
func TestReadToldWaitsForACheck(t *testing.T) {
	now := time.Now()
	read := provider.Allowance{{Used: 80, Resets: now.Add(2 * time.Hour), Span: 5 * time.Hour}}
	inCheck, release := make(chan struct{}), make(chan struct{})
	c := candidate{p: provider.Provider{ID: "relay", AccountCaps: map[string]int{"near": 90},
		Account: &provider.Account{Agent: "plugin:relay", User: "near"}}, model: "relay-model", rest: "relay#near"}
	if !provider.HoldCaps(c.p, "plugin:relay", "near").Holds() {
		t.Fatal("no cap holds the account: the check would never read its usage")
	}
	srv := New()
	var armed atomic.Bool
	var once sync.Once
	old := allowances
	t.Cleanup(func() { allowances = old })
	allowances = func(agent string) map[string]provider.Allowance {
		if agent != "plugin:relay" {
			return nil
		}
		m := map[string]provider.Allowance{"near": read}
		if armed.Load() {
			once.Do(func() { close(inCheck); <-release })
		}
		return m
	}
	who := c.who()
	checked := make(chan struct{})
	go func() {
		defer close(checked)
		armed.Store(true)
		srv.nearCapOf(&capTurn{candidate: &c}, now)
	}()
	<-inCheck
	told := make(chan struct{})
	go func() {
		defer close(told)
		srv.lanes.readThrough(who, 7)
	}()
	select {
	case <-told:
		close(release)
		t.Fatalf("the turns were counted in a reading (%d) while a check that read the usage before it went on", srv.lanes.turnsOf(who).read)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	<-checked
	<-told
	if n := srv.lanes.turnsOf(who).read; n != 7 {
		t.Fatalf("in the reading after the check: %d turns, want 7", n)
	}
}

func cappedRelay(user string) candidate {
	return candidate{
		p: provider.Provider{ID: "relay", AccountCaps: map[string]int{user: 90},
			Account: &provider.Account{Agent: "plugin:" + user, User: user}},
		model: "relay-model", rest: "relay",
	}
}

func relayReadings(t *testing.T, read func(string) float64) {
	t.Helper()
	old := allowances
	t.Cleanup(func() { allowances = old })
	reset := time.Now().Add(2 * time.Hour)
	allowances = func(agent string) map[string]provider.Allowance {
		user, ok := strings.CutPrefix(agent, "plugin:")
		if !ok {
			return nil
		}
		return map[string]provider.Allowance{user: {{Used: read(user), Resets: reset, Span: 5 * time.Hour}}}
	}
}

func TestNearCapUsesOneReadingForTheTurn(t *testing.T) {
	fresh(t)
	now := time.Now()
	c := cappedRelay("near")
	turn := capTurn{candidate: &c}
	s := New()
	defer s.lanes.plan(c.who())()
	reads := 0
	relayReadings(t, func(string) float64 {
		reads++
		if reads == 1 {
			return 89
		}
		return 20
	})
	if h := s.nearCapHeld(&turn, now); h == nil || h.used != 89 || h.ahead <= 1 {
		t.Errorf("one pending turn at 89 of 90 points: hold %+v, %d readings", h, reads)
	}
	if h := s.nearCapHeld(&turn, now.Add(time.Second)); h != nil {
		t.Errorf("still held after the new reading at 20 percent: %+v", h)
	}
	if reads != 2 {
		t.Errorf("two decisions took %d readings", reads)
	}
}

func TestCompactCapDoesNotCountNewRepliesAgainstAnOldReading(t *testing.T) {
	fresh(t)
	c := cappedRelay("near")
	s := New()
	who := c.who()
	reads := 0
	told := make(chan struct{})
	relayReadings(t, func(string) float64 {
		reads++
		if reads == 2 {
			// Three turns finished after the vendor took the reading.
			// Their spending is covered only by a subsequent reply.
			for range 3 {
				done, _, err := s.lanes.take(t.Context(), who, 0, 0, 0, nil)
				if err != nil {
					t.Fatal(err)
				}
				done.finish()
			}
			claim := s.lanes.began(who)
			go func() { defer close(told); claim.told() }()
			select {
			case <-told:
			case <-time.After(150 * time.Millisecond):
			}
		}
		return 80
	})
	msg, _, held := s.compactCapped(t.Context(), &c.p, c.model, nil, false)
	if !held {
		t.Errorf("compaction allowed at 80 of 90 with three outstanding turns: %q", msg)
	}
	select {
	case <-told:
		if n := s.lanes.turnsOf(who).read; n != 3 {
			t.Errorf("after the reply, %d turns in the reading, want 3", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reply did not finish")
	}
}

func TestCompactCapOneAccountDoesNotStopAnother(t *testing.T) {
	fresh(t)
	s := New()
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	relayReadings(t, func(user string) float64 {
		if user == "first" {
			once.Do(func() { close(started); <-release })
		}
		return 20
	})
	check := func(user string) <-chan bool {
		done := make(chan bool, 1)
		go func() {
			c := cappedRelay(user)
			_, _, held := s.compactCapped(t.Context(), &c.p, c.model, nil, false)
			done <- held
		}()
		return done
	}
	first := check("first")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		close(release)
		<-first
		t.Fatal("first account never checked")
	}
	second := check("second")
	select {
	case held := <-second:
		if held {
			t.Error("second account held at 20 of 90")
		}
	case <-time.After(500 * time.Millisecond):
		t.Error("second account waited for the first account's usage")
		close(release)
		<-second
		<-first
		return
	}
	close(release)
	if <-first {
		t.Error("first account held at 20 of 90")
	}
}

func TestNearCapRefusedLocallyCostsNoTurn(t *testing.T) {
	codexSignedIn(t)
	b := newNearCapBackend(t, map[string]float64{"acct-1": 89}, nil, nil)
	close(b.open)
	nearCapAccounts(t, 90, 89)
	if err := provider.SetRPM("codex", 1); err != nil {
		t.Fatal(err)
	}
	shortMinute(t, time.Minute, time.Second)
	clk := holdMinute(t)
	defer clk.release()
	s := New()
	if _, err := s.rpms.reserve("codex@me@example.com", 1, 0, clk.Now()); err != nil {
		t.Fatal(err)
	}
	// A failed refresh leaves only the last known reading to decide on.
	old := readUsageNow
	t.Cleanup(func() { readUsageNow = old })
	readUsageNow = func(context.Context, string, ...string) bool { return false }
	if code, body := resetPost(t, s); code != 429 || !strings.Contains(body, "requests a minute") || len(b.sent()) != 0 {
		t.Fatalf("minute full: %d %.400s, upstream %v", code, body, b.sent())
	}
	clk.advance(time.Minute)
	if code, body := resetPost(t, s); code != 200 || !strings.Contains(body, "pong") || len(b.sent()) != 1 {
		t.Errorf("first turn after the minute: %d %.400s, upstream %v", code, body, b.sent())
	}
}

func TestNearCapHandedSlotIsNotAnEarlierTurn(t *testing.T) {
	v := newComeback(t)
	codexSignedIn(t)
	b := newNearCapBackend(t, map[string]float64{"acct-1": 89}, map[string]float64{"acct-1": 89}, nil)
	nearCapAccounts(t, 90, 89)
	one := 1
	if err := provider.SetAccountConcurrency("codex", "me@example.com", &one); err != nil {
		t.Fatal(err)
	}
	serveOn(t, "mini", "k1", []string{"m"}, v)
	change(t, "mini", oneAtOnce)
	saveGroup(t, provider.Group{Name: "G", Members: []string{"mini/m", "codex/gpt-5.5"}, Routing: provider.Ordered})
	s := New()
	lane := "mini#" + provider.KeyID("k1")
	release, ok := s.lanes.acquire(t.Context(), lane, 1)
	if !ok {
		t.Fatal("mini unavailable")
	}
	open := sync.OnceFunc(func() { close(b.open) })
	var wg sync.WaitGroup
	defer func() { release(); open(); wg.Wait() }()
	direct := postAtOnce(t, s, 1)
	waitFor(t, "the first turn reaching codex", func() bool { return len(b.sent()) == 1 })
	group := make(chan nearReply, 1)
	wg.Go(func() {
		code, body := sendTo(s, "/v1/chat/completions", `{"model":"group/g","messages":[{"role":"user","content":"from group"}]}`)
		group <- nearReply{code, body}
	})
	waitFor(t, "both accounts full", func() bool { return s.Lanes()[lane].Waiting == 1 || len(group) != 0 })
	if len(group) != 0 {
		t.Fatalf("group answered with both accounts busy: %+v", <-group)
	}
	open()
	if r := <-direct; r.code != 200 {
		t.Fatalf("direct: %d %.200s", r.code, r.body)
	}
	waitFor(t, "the queued turn taking the released Codex slot", func() bool { return len(group) > 0 })
	if r := <-group; r.code != 200 || !strings.Contains(r.body, "pong") || len(b.sent()) != 2 {
		t.Fatalf("group on the free account: %d %.360s, upstream %v", r.code, r.body, b.sent())
	}
}
