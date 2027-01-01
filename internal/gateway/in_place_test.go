package gateway

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func candsOf(ids ...string) []candidate {
	cs := make([]candidate, 0, len(ids)+4) // room after them, for a shared append to show
	for _, id := range ids {
		cs = append(cs, candidate{p: provider.Provider{ID: id}, model: "m-" + id, rest: id})
	}
	return cs
}

func placedIDs(cs []candidate) []string {
	var ids []string
	for i := range cs {
		ids = append(ids, cs[i].p.ID)
	}
	return ids
}

func wantPlaced(t *testing.T, what string, cs []candidate, want ...string) {
	t.Helper()
	if got := placedIDs(cs); !slices.Equal(got, want) {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

// The candidate moved is the copy given, which may have its provider's new
// address, and the list it is moved in, which the trace may hold, stays as
// it is.
func TestMovedToLeavesTheListAlone(t *testing.T) {
	cands := candsOf("a", "b", "c", "d")
	c := cands[2]
	c.p.Chat = "http://new"
	ahead := movedTo(cands, 2, 0, &c)
	wantPlaced(t, "ahead", ahead, "c", "a", "b", "d")
	if ahead[0].p.Chat != "http://new" {
		t.Errorf("moved the list's copy, not the one given: %q", ahead[0].p.Chat)
	}
	wantPlaced(t, "last", movedTo(cands, 0, 3, &cands[0]), "b", "c", "d", "a")
	wantPlaced(t, "the list", cands, "a", "b", "c", "d")
	if cands[2].p.Chat != "" {
		t.Error("the list's own candidate was given the new address")
	}
}

func TestSomeOfAndAnyOpen(t *testing.T) {
	if someOf(nil, func(*int) bool { return true }) || !someOf([]int{1, 2}, func(n *int) bool { return *n == 2 }) || someOf([]int{1}, func(n *int) bool { return *n == 2 }) {
		t.Error("someOf")
	}
	shut := []Weighed{{Barred: true}, {Held: true}, {Capped: 1}, {StandIn: true}}
	if anyOpen(shut) {
		t.Error("each was left out for good, one is said open")
	}
	if !anyOpen(append(shut, Weighed{ID: "w"})) {
		t.Error("the one left out as too small isn't said open")
	}
}

func idsOf(cs []candidate) string {
	var b strings.Builder
	for i := range cs {
		b.WriteString(cs[i].rest)
	}
	return b.String()
}

// indexOf, lessThose, firstTo and movedOne give what the slices functions
// they stand in for gave, and leave the list they are given as it was, the
// room after it included.
func TestListsInPlaceLeaveTheListAlone(t *testing.T) {
	is := func(id string) func(*candidate) bool {
		return func(c *candidate) bool { return strings.Contains(id, c.rest) }
	}
	cs := candsOf("a", "b", "c", "d")
	room := cs[:cap(cs)]
	same := func(what string) {
		t.Helper()
		if idsOf(room) != "abcd" {
			t.Fatalf("%s wrote into the list: %q", what, idsOf(room))
		}
	}
	if at := indexOf(cs, is("c")); at != 2 {
		t.Errorf("indexOf c = %d", at)
	}
	if at := indexOf(cs, is("x")); at != -1 {
		t.Errorf("indexOf x = %d", at)
	}
	for gone, want := range map[string]string{"x": "abcd", "a": "bcd", "bc": "ad", "d": "abc", "abcd": ""} {
		left := lessThose(cs, is(gone))
		if idsOf(left) != want {
			t.Errorf("without %s: %q, want %q", gone, idsOf(left), want)
		}
		if gone == "x" && &left[0] != &cs[0] {
			t.Error("a list nothing goes from was copied")
		}
		if gone == "abcd" && left != nil {
			t.Error("a list with nothing left isn't nil")
		}
		left = append(left, candidate{rest: "z"}) // must not land in cs's room
		if gone != "x" {
			left[0].rest = "y"
		}
		same("lessThose " + gone)
	}
	for from := range cs {
		for to := range cs {
			got := movedOne(cs, from, to)
			want := []byte("abcd")
			one := want[from]
			want = slices.Insert(slices.Delete(want, from, from+1), to, one)
			if idsOf(got) != string(want) {
				t.Errorf("movedOne %d to %d: %q, want %q", from, to, idsOf(got), want)
			}
			got[0].rest = "y"
			same("movedOne")
		}
		if got, want := idsOf(firstTo(cs, from)), idsOf(movedOne(cs, from, 0)); got != want {
			t.Errorf("firstTo %d: %q, want %q", from, got, want)
		}
	}
}

// withKeyOn's candidate is made in the list: every field is this key's, with
// nothing left of what the room after the list held.
func TestWithKeyOnLeavesNothingOver(t *testing.T) {
	p := provider.Provider{ID: "box", Name: "Box", Key: "k0", Models: []string{"m"}}
	k := provider.KeyOn{KeyAccount: provider.KeyAccount{Key: "k1", Name: "one"}, Of: 2, Rank: 3}
	held := &capHold{}
	fresh := withKeyOn(nil, &p, &k, "m", held, true)
	dirty := candsOf("a", "b")
	dirty[:3][2] = candidate{
		p:     provider.Provider{ID: "old", Name: "Old", Chat: "old", Models: []string{"old"}, Off: true},
		model: "old", rest: "old", rank: 9, size: 7, effort: "old",
		media: true, decides: true, fast: true, ultra: true,
	}
	over := withKeyOn(dirty, &p, &k, "m", held, true)
	if len(over) != 3 || !reflect.DeepEqual(over[2], fresh[0]) {
		t.Errorf("over an older entry: %+v, want %+v", over[len(over)-1], fresh[0])
	}
	c := &fresh[0]
	if c.p.ID != "box" || c.p.Key != "k1" || c.model != "m" || c.rest != "box#"+provider.KeyID("k1") || c.rank != 3 || c.capped != held || !c.pastCap {
		t.Errorf("candidate = %+v", *c)
	}
	if p.Key != "k0" {
		t.Error("the provider was written to")
	}
}

// A list restLast finds in order is given back as it is, not copied. One it
// reorders is its own, stable within each place, and the caller's stays.
func TestRestLastInPlace(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	mine := func(cs []candidate) planned {
		pl := planned{order: make([]Weighed, len(cs))}
		for i := range cs {
			pl.order[i].Provider = cs[i].rest
		}
		return pl
	}
	cs := candsOf("rl-a", "rl-b", "rl-c", "rl-d")
	pl := mine(cs)
	out, got := restLast(cs, pl)
	if &out[0] != &cs[0] || &got.order[0] != &pl.order[0] {
		t.Error("a list already in order was copied")
	}
	for _, i := range []int{0, 2} {
		key := cs[i].restKey()
		restingUntil.Lock()
		restingUntil.m[key] = time.Now().Add(time.Minute)
		restingUntil.Unlock()
		t.Cleanup(func() { restingUntil.Lock(); delete(restingUntil.m, key); restingUntil.Unlock() })
	}
	pl = mine(cs)
	out, got = restLast(cs, pl)
	if idsOf(out) != "rl-brl-drl-arl-c" {
		t.Errorf("order %q", idsOf(out))
	}
	for i := range out {
		if got.order[i].Provider != out[i].rest || (got.order[i].Rest != nil) != (i > 1) {
			t.Errorf("row %d is %s's (rest %v), candidate %s", i, got.order[i].Provider, got.order[i].Rest, out[i].rest)
		}
	}
	if idsOf(cs) != "rl-arl-brl-crl-d" {
		t.Errorf("the caller's list became %q", idsOf(cs))
	}
}
