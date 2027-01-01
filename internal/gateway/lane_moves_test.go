package gateway

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/provider/providertest"
)

// 01huadalang on Discord (11-01): three ZCode accounts at three requests
// at once each, the first two resting after a 405. Every request went to
// the third, and those over its three waited in its queue; once the first
// two were back, the waiting ones waited on behind the third's long turns,
// under Smart, In turn and with Stays off alike, until its requests were
// cut by hand. A request waiting in a full lane goes to the first other
// key or account with room that isn't resting (waitMate) as soon as there
// is one: one back from its rest, lifted by hand (Try now) or run out.
// While they rest, the full lane gives way to neither (laneMate): its lane
// is free only because it rests. With two accounts at once (ZCode's
// plugin's maxAccounts), the third, which took a seat while the first two
// rested, is a reserve again once they are back, and those waiting for it
// go to the two.
func TestWaitingRequestGoesToAccountBackFromRest(t *testing.T) {
	for _, mode := range []string{"", provider.Rotate} {
		for _, aff := range []string{"", provider.AffinityOff} {
			for _, lift := range []string{"lifted", "ran out"} {
				t.Run(fmt.Sprintf("routing=%q/stays=%q/%s", mode, aff, lift), func(t *testing.T) {
					waitingGoesBack(t, mode, aff, lift == "lifted")
				})
			}
		}
	}
}

func waitingGoesBack(t *testing.T, mode, aff string, lift bool) {
	fresh(t)
	v, _ := slowUp(t)
	rec := &atOnceKeys{next: v}
	up := httptest.NewServer(rec)
	t.Cleanup(up.Close)
	three, two := 3, 2
	if err := provider.Save(provider.Provider{ID: "zc", Name: "ZC", Key: "k1", Keys: []provider.KeyAccount{{Key: "k2"}, {Key: "k3"}}, Models: []string{"m"}, Chat: up.URL + "/v1",
		Routing: mode, MaxConcurrency: &three, MaxAccounts: &two}); err != nil {
		t.Fatal(err)
	}
	if aff != "" {
		if err := providertest.SetAffinity("zc", aff); err != nil {
			t.Fatal(err)
		}
	}
	key := func(k string) string { return "zc#" + provider.KeyID(k) }
	// the first two rest after ZCode's 405
	restFor := func(d time.Duration) {
		restingUntil.Lock()
		for _, k := range []string{"k1", "k2"} {
			restingUntil.m[key(k)] = time.Now().Add(d)
			restingUntil.note[key(k)] = Rest{Why: failOther, Status: 405, Key: key(k)}
		}
		restingUntil.Unlock()
	}
	restFor(time.Hour)

	g := newLaneRig(t)
	count := func(k string) int {
		n := 0
		for _, got := range rec.seen() {
			if got == k {
				n++
			}
		}
		return n
	}
	waiting := func() int {
		n := 0
		for _, l := range g.s.Lanes() {
			n += l.Waiting
		}
		return n
	}
	tags := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}
	for _, tag := range tags[:3] {
		g.send(context.Background(), "/v1/chat/completions", "zc/m", tag)
	}
	within(t, "three out at k3", func() bool { return count("k3") == 3 })
	for _, tag := range tags[3:] {
		g.send(context.Background(), "/v1/chat/completions", "zc/m", tag)
	}
	within(t, "six waiting for k3", func() bool { return g.s.Lanes()[key("k3")].Waiting == 6 })
	if n1, n2 := count("k1"), count("k2"); n1+n2 > 0 {
		t.Fatalf("k1 asked %d, k2 %d while resting: a full lane gave way to one resting", n1, n2)
	}
	if lift {
		g.s.Unrest(key("k1"))
		g.s.Unrest(key("k2"))
	} else {
		// the rests now end in a moment, as if set so: the waiting ones
		// look once more (as when they queued) and find them resting, so
		// what moves them is the end itself, well before laneRecheck
		restFor(300 * time.Millisecond)
		g.s.lanes.signal()
	}
	// back: the six waiting go to the two, three each, at once, while
	// the third's three are still out
	within(t, "the waiting ones at k1 and k2", func() bool { return count("k1") == 3 && count("k2") == 3 && waiting() == 0 })
	if n := count("k3"); n != 3 {
		t.Fatalf("k3 asked %d, want its three only", n)
	}
	// rec counts a request before it reaches v: all nine at v at once
	within(t, "nine at the vendor", func() bool { return len(v.seen()) == 9 })
	for _, tag := range tags {
		close(v.gate(tag))
	}
	for range tags {
		if r := g.reply(); r.err != nil || !strings.Contains(r.body, "[DONE]") {
			t.Fatalf("reply %+v", r)
		}
	}
	if v.most != 9 {
		t.Fatalf("most out at once = %d, want 9: three on each", v.most)
	}
	within(t, "every slot given back", func() bool { return len(g.s.Lanes()) == 0 })
}

// A request waiting for a key whose slots are all out goes to another key
// of its provider once one of that one's is given back, under every
// routing, rather than waiting for the one it first queued for. The lane
// it goes to has no queue of its own: who waits there goes first.
func TestWaitingRequestTakesSlotGivenBackElsewhere(t *testing.T) {
	for _, tc := range []struct {
		mode   string
		capped bool
	}{
		{"", false}, {provider.Ordered, false}, {provider.Rotate, false}, {provider.LeastUsed, false}, {provider.Ordered, true},
	} {
		name := fmt.Sprintf("routing=%q", tc.mode)
		if tc.capped {
			name += "/capped"
		}
		t.Run(name, func(t *testing.T) {
			fresh(t)
			v, _ := slowUp(t)
			rec := &atOnceKeys{next: v}
			up := httptest.NewServer(rec)
			t.Cleanup(up.Close)
			ask := "two/m"
			if tc.capped {
				ask = "auto/m"
				writeAt(t, provider.Path(), `{"groups":[{"id":"auto-m","members":["two/m","other/m"],"off":["other/m"],"routing":"order","caps":{"two/m":1}}]}`)
				if err := provider.Save(provider.Provider{ID: "other", Name: "Other", Key: "k3", Models: []string{"m"}, Chat: up.URL + "/v1"}); err != nil {
					t.Fatal(err)
				}
			}
			one := 1
			if err := provider.Save(provider.Provider{ID: "two", Name: "Two", Key: "k1", Keys: []provider.KeyAccount{{Key: "k2"}}, Models: []string{"m"}, Chat: up.URL + "/v1",
				Routing: tc.mode, MaxConcurrency: &one}); err != nil {
				t.Fatal(err)
			}
			g := newLaneRig(t)
			waiting := func() int {
				n := 0
				for _, l := range g.s.Lanes() {
					n += l.Waiting
				}
				return n
			}
			g.send(context.Background(), "/v1/chat/completions", "two/m", "a")
			within(t, "a out", func() bool { return len(v.seen()) == 1 })
			g.send(context.Background(), "/v1/chat/completions", "two/m", "b")
			within(t, "b out", func() bool { return len(v.seen()) == 2 })
			g.send(context.Background(), "/v1/chat/completions", ask, "c")
			within(t, "c waiting", func() bool { return waiting() == 1 })
			if tc.capped {
				g.send(t.Context(), "/v1/chat/completions", ask, "d")
				within(t, "d waiting for c's group slot", func() bool { return g.s.capsWaiting() == 1 })
			}
			// whichever key c waits for, the other one's request ends
			// first: c goes there
			keys := rec.seen()
			waitsFor := ""
			for who, l := range g.s.Lanes() {
				if l.Waiting == 1 {
					waitsFor = who
				}
			}
			end, other := "a", keys[0] // c waits for b's key: a's ends
			if waitsFor == "two#"+provider.KeyID(keys[0]) {
				end, other = "b", keys[1] // c waits for a's key: b's ends
			}
			close(v.gate(end))
			if r := g.reply(); r.tag != end {
				t.Fatalf("reply %+v, want %s", r, end)
			}
			within(t, "c sent to "+other, func() bool { return len(v.seen()) == 3 })
			if got := rec.seen(); got[2] != other {
				t.Fatalf("keys asked %v: c went to %s, want %s, the one whose slot was given back", got, got[2], other)
			}
			if n := waiting(); n != 0 {
				t.Fatalf("%d still waiting", n)
			}
			if tc.capped && g.s.capsWaiting() != 1 {
				t.Fatal("changing keys gave c's group slot to d before c finished")
			}
			for _, tag := range []string{"a", "b", "c"} {
				if tag != end {
					close(v.gate(tag))
				}
			}
			for range 2 {
				if r := g.reply(); r.err != nil || !strings.Contains(r.body, "[DONE]") {
					t.Fatalf("reply %+v", r)
				}
			}
			if tc.capped {
				within(t, "d reached the provider", func() bool { return len(v.seen()) == 4 })
				close(v.gate("d"))
				if r := g.reply(); r.tag != "d" || r.err != nil || !strings.Contains(r.body, "[DONE]") {
					t.Fatalf("last reply %+v", r)
				}
			}
			within(t, "every slot given back", func() bool { return len(g.s.Lanes()) == 0 })
		})
	}
}

// One waiting elsewhere is given an account near its usage cap with its one
// turn: no other is given it meanwhile, and what it doesn't use all comes
// back.
func TestWaitMateTakesTheTurnNearTheCap(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	if err := provider.SetAccountCap("codex", "spare@example.com", 90); err != nil {
		t.Fatal(err)
	}
	nearAt(t, map[string]float64{"me@example.com": 20, "spare@example.com": 86})
	p, err := provider.Find("codex")
	if err != nil {
		t.Fatal(err)
	}
	var cs []candidate
	for _, user := range []string{"me@example.com", "spare@example.com"} {
		c := candidate{p: *p, rest: "codex@" + user, model: "gpt-5.5"}
		c.p.Account = &provider.Account{Agent: "codex", User: user}
		cs = append(cs, c)
	}
	s := New()
	take := func() (*candidate, attemptSeat) {
		mate, there, _ := s.waitMate(nil, cs, 0, false, nil, nil, true)
		return mate, there
	}
	for range 2 {
		mate, there := take()
		if mate == nil || mate.who() != cs[1].who() {
			t.Fatalf("given %v, want the account near its cap", mate)
		}
		if mate, _ := take(); mate != nil {
			t.Fatal("two turns at once near the cap")
		}
		there.discard()
	}
}

func TestWaitMateKeepsAccountAndModelDistinct(t *testing.T) {
	fresh(t)
	s := New()
	makeCandidate := func(user, model string) candidate {
		return candidate{p: provider.Provider{ID: "relay", Account: &provider.Account{Agent: "claude", User: user}}, rest: "relay@" + user, model: model}
	}
	cs := []candidate{makeCandidate("team", "vision|long"), makeCandidate("team|vision", "long")}
	mate, release, _ := s.waitMate(nil, cs, 0, true, nil, nil, false)
	defer release.discard()
	if mate == nil || mate.who() != cs[1].who() || mate.model != cs[1].model {
		t.Fatal("a free account was mistaken for the route already tried")
	}
}

func TestWaitMateUsesFirstAvailableMinute(t *testing.T) {
	fresh(t)
	synctest.Test(t, func(t *testing.T) {
		var s Server
		now := time.Now()
		var choices []candidate
		for _, m := range []struct {
			id    string
			opens time.Duration
		}{{"a", 20 * time.Second}, {"b", time.Second}} {
			c := candidate{p: provider.Provider{ID: m.id, Key: m.id, MaxRPM: 1}, model: "m"}
			if _, err := s.rpms.reserve(c.who(), 1, 0, now.Add(m.opens-rpmSpan())); err != nil {
				t.Fatal(err)
			}
			choices = append(choices, c)
		}
		w := s.sideWalk(choices, true)
		defer w.queue.close()
		c, seat, err := w.nextSeat(t.Context(), &s, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer seat.discard()
		if waited := time.Since(now); c.p.ID != "b" || waited != time.Second {
			t.Fatalf("got %s after %s, want b at its first free second", c.p.ID, waited)
		}
	})
}

func TestWaitMateRespectsWaitingOrderWhenLimitChanges(t *testing.T) {
	for _, n := range []int{0, 2, 3} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			fresh(t)
			s := New()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cs := []candidate{{p: provider.Provider{ID: "a"}, model: "m", rest: "a"}, {p: provider.Provider{ID: "b", MaxConcurrency: &n}, model: "m", rest: "b"}}
			release, ok := s.lanes.acquire(ctx, "b", 1)
			if !ok {
				t.Fatal("first request could not take a slot")
			}
			defer release()
			queued := make(chan func(), 1)
			go func() { own, _ := s.lanes.acquire(ctx, "b", 1); queued <- own }()
			defer func() {
				cancel()
				if own := <-queued; own != nil {
					own()
				}
			}()
			waitFor(t, "second request waiting", func() bool { return s.Lanes()["b"].Waiting == 1 })
			mate, rel, _ := s.waitMate(nil, cs, 0, true, nil, nil, false)
			defer rel.discard()
			if q := s.Lanes()["b"].Waiting; q != 0 {
				t.Errorf("limit %d: %d earlier requests still waiting", n, q)
			}
			if (mate != nil) != (n != 2) {
				t.Errorf("limit %d: moving request got a spare slot: %v", n, mate != nil)
			}
		})
	}
}

func BenchmarkWaitMate(b *testing.B) {
	b.Setenv("XDG_CONFIG_HOME", b.TempDir())
	b.Setenv("XDG_CACHE_HOME", b.TempDir())
	for _, n := range []int{8, 64} {
		for _, maxAccounts := range []int{0, 2} {
			b.Run(fmt.Sprintf("keys=%d/max=%d", n, maxAccounts), func(b *testing.B) {
				s := New()
				limit := 1
				cs := make([]candidate, n)
				for i := range cs {
					key := fmt.Sprintf("key%d", i)
					cs[i] = candidate{p: provider.Provider{ID: "pool", Key: key, MaxAccounts: &maxAccounts, MaxConcurrency: &limit}, model: "m", rank: i, rest: "pool#" + provider.KeyID(key)}
				}
				b.ReportAllocs()
				for b.Loop() {
					mate, release, _ := s.waitMate(nil, cs, 0, false, nil, cs, false)
					if mate == nil || mate.rank != 1 {
						b.Fatal("did not find the next free account")
					}
					release.discard()
				}
			})
		}
	}
}

// Every waiter can use the second route's outer group, but its inner
// group or its account is full. They should check it once on arrival
// and once per actual release, even when several limits apply to it.
func TestWaitForCappedMemberDoesNotWakeItself(t *testing.T) {
	for _, blocked := range []string{"account", "inner"} {
		t.Run(blocked, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var s Server
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				hold := func(key string) func() {
					release, ok := s.lanes.acquire(ctx, key, 1)
					if !ok {
						t.Fatalf("could not occupy %s", key)
					}
					return release
				}
				first := hold("first")
				defer first()
				release := hold(blocked)
				const n = 16
				moves := make(chan func(), n)
				freed := 0
				for range n {
					go func() {
						limit := 1
						other := candidate{p: provider.Provider{ID: "account", MaxConcurrency: &limit}, model: "m", rest: "account",
							caps: []memberCap{{key: "outer", limit: 1}, {key: "inner", limit: 1}}}
						checks := 0
						var moved seatRelease
						move := func() (bool, time.Time) {
							checks++
							if checks > freed+1 {
								t.Errorf("checked %d times after only %d releases", checks, freed)
								cancel()
								return false, time.Time{}
							}
							var err error
							moved, _, err = s.takeSeat(ctx, &other, -1, 0, nil)
							return err == nil, time.Time{}
						}
						rel, _, err := s.lanes.take(ctx, "first", 1, 0, 0, move)
						rel.discard()
						if err == errMoved {
							moves <- moved.finish
						}
					}()
				}
				synctest.Wait()
				if count := s.Lanes()["first"].Waiting; count != n {
					t.Fatalf("%d waiting before a release, want %d", count, n)
				}
				for range n {
					freed++
					release()
					synctest.Wait()
					if len(moves) != 1 {
						t.Fatalf("release %d let %d requests move, want one", freed, len(moves))
					}
					release = <-moves
				}
				release()
				first()
				if active := s.Lanes(); len(active) != 0 {
					t.Fatalf("slots left after all requests: %v", active)
				}
			})
		})
	}
}
