package budget

import (
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// A request holds what the latest calls like it wrote: its key's own of the
// same model, by whichever name either asks for it, and anyone's while the
// key has made none. While nobody has made one it holds the most it may
// write.
func TestReservationIsOfCallsLikeIt(t *testing.T) {
	holdHome(t)
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.Local)
	calls := func(n int, key, model string, out, status int) {
		for range n {
			Append(usage.Record{Time: now, Provider: "relay", Model: model, Requested: "relay/" + model, Input: 100, Output: out, Status: status, CallerKeyID: key})
		}
	}
	// what a request of 400 bytes, 100 tokens, holds for its reply
	holds := func(key, model string, asks int64) int64 {
		t.Helper()
		lim := &access.Limit{Period: "day", Tokens: 1_000_000}
		release, _, refused := Reserve(access.Identity{KeyID: key, Limit: lim}, 400, asks, model, now)
		if refused != nil {
			t.Fatal(refused)
		}
		defer release()
		return Of(access.Key{ID: key, Limit: lim}, now).Reserved - 100
	}
	want := func(what, key, model string, asks, reply int64) {
		t.Helper()
		if got := holds(key, model, asks); got != reply {
			t.Errorf("%s: a request of %s for %s holds %d tokens for its reply, want %d", what, key, model, got, reply)
		}
	}
	want("nobody has called it", "friend", "m9", 0, provider.UnknownOutput)
	want("nobody has called it, and it asks for less", "friend", "m9", 500, 500)
	calls(3, "owner", "m9", 200, 200)
	want("the owner has called it", "friend", "m9", 0, 200)
	calls(2, "friend", "m9", 3000, 200)
	want("its own calls", "friend", "m9", 0, 3000)
	want("its own calls", "owner", "m9", 0, 200)
	for _, name := range []string{"relay/m9", "m9[1m]", "m9:high"} {
		want("another name", "friend", name, 0, 3000)
	}
	want("another model", "friend", "m2", 0, holds("nobody", "m2", 0))
	calls(5, "friend", "m9", 0, 500)
	want("calls that failed say nothing", "friend", "m9", 0, 3000)
	calls(40, "friend", "m9", 100, 200)
	if got := holds("friend", "m9", 0); got < 100 || got > 1000 {
		t.Errorf("after 40 calls of 100 tokens a request holds %d for its reply, still going by the two of 3000 before", got)
	}
}

// A request for a routing group holds what the calls that asked for the
// group came to, whichever of its members answered them, not what calls to
// another member did.
func TestReservationOfAGroupIsOfItsOwnCalls(t *testing.T) {
	holdHome(t)
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.Local)
	for _, id := range []string{"relay", "cheap"} {
		if err := provider.Save(provider.Provider{ID: id, Name: id, Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"shared-a", "shared-b"}}); err != nil {
			t.Fatal(err)
		}
	}
	lim := &access.Limit{Period: "day", Tokens: 1_000_000}
	for model, answers := range map[string]string{"shared-a": "relay", "shared-b": "cheap"} {
		if err := provider.SwitchGroup("auto-"+model, true); err != nil {
			t.Fatal(err)
		}
		other := map[string]string{"relay": "cheap", "cheap": "relay"}[answers]
		Append(usage.Record{Time: now, Provider: other, Model: model, Requested: other + "/" + model, Output: 100, Status: 200, CallerKeyID: "k"})
		Append(usage.Record{Time: now, Provider: answers, Model: model, Requested: model, Output: 3000, Status: 200, CallerKeyID: "k"})
		release, _, refused := Reserve(access.Identity{KeyID: "k", Limit: lim}, 0, 0, model, now)
		if refused != nil {
			t.Fatal(refused)
		}
		if held := Of(access.Key{ID: "k", Limit: lim}, now).Reserved; held != 3000 {
			t.Errorf("%s, that %s answers with 3,000 tokens, holds %d", model, answers, held)
		}
		release()
	}
}

// A key turned away for its requests in flight alone is told to come back
// soon: they leave what they don't use. One that is spent on another of its
// limits is told that one, and when it resets, though the other resets
// later.
func TestRefusedForRequestsInFlight(t *testing.T) {
	holdHome(t)
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.Local)
	who := access.Identity{KeyID: "k", KeyName: "Friend", Limit: &access.Limit{Period: "month", Tokens: 2000},
		More: []access.Limit{{Period: "day", Tokens: 1000}}}
	release, _, refused := Reserve(who, 400, 1000, "m9", now) // holds 1,100
	if refused != nil {
		t.Fatal(refused)
	}
	defer release()
	_, _, refused = Reserve(who, 400, 1000, "m9", now)
	if refused == nil {
		t.Fatal("let in beside 1,100 tokens held of a day's 1,000")
	}
	if wait := refused.RetryAfter(now); wait < 1 || wait > 60 || strings.Contains(refused.Error(), "resets at") {
		t.Errorf("nothing is spent, and it is told to come back in %d seconds: %s", wait, refused)
	}
	// 1,000 spent of the day's 1,000, and 1,000 with 1,100 held of the month's 2,000
	Append(usage.Record{Time: now, Provider: "relay", Model: "m9", Requested: "m9", Input: 1000, Status: 200, CallerKeyID: "k"})
	_, _, refused = Reserve(who, 400, 1000, "m9", now)
	if refused == nil {
		t.Fatal("let in with the day spent")
	}
	if refused.Period != "day" || refused.RetryAfter(now) != 12*60*60 {
		t.Errorf("with the day spent it is told of the %s, to come back in %d seconds; want midnight, 43200 away: %s", refused.Period, refused.RetryAfter(now), refused)
	}
}
