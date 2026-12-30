package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// A key that may see this computer's usage (#6211) is told what a member
// whose accounts all sit out waits for and until when, of the one back
// soonest, and how many rest beside one that is ready: never what the
// vendor said nor whose it is. Any other key is told what it was before,
// to the byte.
func TestRemotePlanTellsRests(t *testing.T) {
	soon, late := time.Now().Add(20*time.Minute).UTC(), time.Now().Add(5*time.Hour).UTC()
	row := func(p, who string, r *Rest) PlanRow {
		return PlanRow{Weighed: Weighed{Provider: p, Name: p, Model: "m", Kind: "account", Who: who, Rest: r}}
	}
	rest := func(until time.Time) *Rest {
		return &Rest{Why: failQuota, Status: 429, By: "window", Until: until, Error: "dee@example.com is out", Link: "https://verify.example", Vendor: "V", Key: "codex@dee@example.com", Model: "m"}
	}
	capped := func(p string, back *time.Time, unread string, out bool) PlanRow {
		r := row(p, "cap@example.com", nil)
		r.Capped, r.CapBack, r.Unread, r.SignedOut = 80, back, unread, out
		return r
	}
	pl := GroupPlan{
		Rows: []PlanRow{row("some", "a@example.com", nil), row("some", "b@example.com", rest(late)), row("all", "c@example.com", rest(late)), row("all", "dee@example.com", rest(soon)), row("fine", "e@example.com", nil)},
		Out:  []PlanRow{capped("cap", &late, "", false), capped("capnow", nil, "", false), capped("unread", nil, "not read yet", false), capped("gone", &late, "", true)},
	}
	g := provider.Group{ID: "r", Name: "R"}
	members := func(rests bool) (map[string]RemotePlanMember, string) {
		t.Helper()
		b, err := json.Marshal(remotePlanOf(g, nil, pl, rests))
		if err != nil {
			t.Fatal(err)
		}
		var got RemotePlan
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if got.Rests != rests {
			t.Errorf("rests told: %v, want %v", got.Rests, rests)
		}
		by := map[string]RemotePlanMember{}
		for _, m := range got.Members {
			by[m.Provider] = m
		}
		return by, string(b)
	}
	plain, said := members(false)
	if strings.Contains(said, "rest") || strings.Contains(said, "until") {
		t.Errorf("a key without the permission is told of a rest: %s", said)
	}
	if m := plain["all"]; m.N != 2 || m.Ready != 0 {
		t.Errorf("counted as %+v", m)
	}
	by, said := members(true)
	for _, no := range []string{"example.com", "verify", "is out", "codex@"} {
		if strings.Contains(said, no) {
			t.Errorf("the plan says %q: %s", no, said)
		}
	}
	for p, want := range map[string]struct {
		resting int
		cap     bool
		until   *time.Time
	}{"some": {1, false, &late}, "all": {2, false, &soon}, "fine": {}, "cap": {1, true, &late}, "capnow": {resting: 1, cap: true}, "unread": {}, "gone": {}} {
		m := by[p]
		if m.Resting != want.resting || (m.Rest != nil) != (want.resting > 0) {
			t.Errorf("%s: %+v, want %+v", p, m, want)
			continue
		}
		if m.Rest == nil {
			continue
		}
		if m.Rest.Cap != want.cap || m.Rest.Why != failQuota || (m.Rest.Until == nil) != (want.until == nil) || want.until != nil && !m.Rest.Until.Equal(*want.until) {
			t.Errorf("%s waits for %+v, want %+v", p, m.Rest, want)
		}
	}
	if r := by["all"].Rest; r.Status != 429 || r.By != "window" {
		t.Errorf("why it rests: %+v", r)
	}
}

// Over HTTP the permission decides it: the same key told nothing of a rest
// before the owner turns it on, and told it after.
func TestRemotePlanRestsNeedThePermission(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "")
	if err := provider.Save(provider.Provider{ID: "ra", Name: "RA", Key: "k-a", Models: []string{"m"}, Chat: "http://127.0.0.1:9/v1"}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{Name: "R", Members: []string{"ra/m"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	keys, secrets := newCaller(t, "air")
	h := lanGuard(New().Handler())
	get := func() string {
		t.Helper()
		r := httptest.NewRequest("GET", provider.RemotePlanPath+"?model=group/r", nil)
		r.RemoteAddr = "192.168.1.9:5000"
		r.Header.Set("Authorization", "Bearer "+secrets[0])
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		return w.Body.String()
	}
	if s := get(); strings.Contains(s, `"rests"`) {
		t.Errorf("told with the permission off: %s", s)
	}
	if _, err := access.Update("usage-key", access.Change{Key: keys[0].ID, Usage: true}); err != nil {
		t.Fatal(err)
	}
	if s := get(); !strings.Contains(s, `"rests":true`) {
		t.Errorf("not told with the permission on: %s", s)
	}
	// off again, from the next request
	if _, err := access.Update("usage-key", access.Change{Key: keys[0].ID}); err != nil {
		t.Fatal(err)
	}
	if s := get(); strings.Contains(s, `"rest`) {
		t.Errorf("still told with the permission off again: %s", s)
	}
}

// A plan read is kept: the Routing page asks on every redraw, and the
// remote magpie is asked once a while, or again when asked fresh; a
// failed read is unknown, kept as one, and never an empty group.
func TestRemoteMagpiePlanKept(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "")
	asked := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		if r.URL.Path != provider.RemotePlanPath || r.Header.Get("Authorization") != "Bearer k-office" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Query().Get("model") {
		case "group/r":
			w.Write([]byte(`{"id":"r","name":"R","routing":"ordered","members":[{"provider":"a","name":"A","model":"m","kind":"provider","n":1,"ready":1}]}`))
		case "group/old":
			// a magpie before plans answers its own page
			w.Write([]byte(`<!doctype html><title>MegaPie</title>`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(up.Close)
	id, err := provider.Add(provider.Provider{ID: "office", Name: "Office", Preset: provider.RemoteMagpiePreset, Key: "k-office", Chat: strings.TrimPrefix(up.URL, "http://")})
	if err != nil {
		t.Fatal(err)
	}
	office, err := provider.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	read := func(model string, fresh bool) error {
		t.Helper()
		raw, err := provider.RemotePlan(context.Background(), *office, "", model, fresh)
		if err == nil && !strings.Contains(string(raw), `"members"`) {
			t.Errorf("%s: a plan without members: %s", model, raw)
		}
		return err
	}
	for range 5 {
		if err := read("group/r", false); err != nil {
			t.Fatal(err)
		}
	}
	if asked != 1 {
		t.Errorf("five reads asked the remote %d times, want once", asked)
	}
	// asked fresh just after: the read kept is new enough
	read("group/r", true)
	if asked != 1 {
		t.Errorf("a fresh read just after asked again: %d", asked)
	}
	for _, model := range []string{"group/old", "group/gone"} {
		for range 3 {
			if err := read(model, false); err == nil {
				t.Errorf("%s: a plan read where the remote has none", model)
			}
		}
	}
	if asked != 3 {
		t.Errorf("failed reads asked %d times in all, want once each", asked-1)
	}
}
