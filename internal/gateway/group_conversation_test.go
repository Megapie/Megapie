package gateway

import (
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
)

// Where one conversation's turns go through a group's providers and their
// keys: what the Routing groups page draws (memberTurns,
// routing/memberflow.js; member-flow.test.cjs has the same turns).
func TestGroupConversationTurns(t *testing.T) {
	const day = 24 * time.Hour
	for _, c := range []struct {
		name         string
		group, x     string
		quota        bool   // the keys' weeks are known: x2's renews first
		turns, fresh string // who was asked at each turn; where new conversations go
	}{
		// a key out of quota as the conversation returns gives way to its
		// provider's next, and the provider to the next one with none left
		{"in order", provider.Ordered, "", false, "x1 | x1>x2 | x2>y1 | x1", "x1 x1"},
		{"in order, keys in turn", provider.Ordered, provider.Rotate, false, "x1 | x1>x2 | x2>y1 | x2", "x1 x2"},
		{"quota not known", "", "", false, "x1 | x1>x2 | x2>y1 | x1", "x1 x1"},
		// one nearly used up is left before it is asked
		{"quota first", "", "", true, "x2 | x1 | y1 | y1", "y1 y1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh(t)
			sticks.Lock()
			sticks.m = map[string]stick{}
			sticks.Unlock()
			now := time.Now()
			of := map[string]provider.Allowance{}
			if c.quota {
				of["x1"], of["x2"], of["y1"] = week(62, now.Add(5*day)), week(40, now.Add(2*day)), week(20, now.Add(6*day))
			}
			keyWindows(t, of)
			v := &keyed{fail: map[string]int{}}
			serveOn(t, "xx", "x1", []string{"m"}, v, "x2")
			serveOn(t, "yy", "y1", []string{"m"}, v)
			provider.SetRouting("xx", c.x)
			on := true
			if err := provider.ConfigureGroup("auto-m", nil, &c.group, &on); err != nil {
				t.Fatal(err)
			}
			for _, pool := range []string{"xx", "yy", provider.GroupPrefix + "auto-m"} {
				routes.Forget(pool)
			}
			s := New()
			ask := func(session, msgs string) string {
				n := len(v.tried)
				if code, body := postAs(t, s, session, `{"model":"group/auto-m","messages":[`+msgs+`]}`); code != 200 {
					t.Fatalf("%d %s", code, body)
				}
				return strings.Join(v.tried[n:], ">")
			}
			msgs := `{"role":"user","content":"hi"}`
			got := []string{ask("s1", msgs)}
			for turn := 2; turn <= 4; turn++ {
				switch {
				case turn == 2 && c.quota:
					of["x2"] = week(99, now.Add(2*day))
				case turn == 3 && c.quota:
					of["x1"] = week(99, now.Add(5*day))
				case c.quota: // x2's week renewed
					of["x2"] = week(0, now.Add(7*day))
				case turn == 2:
					v.fail = map[string]int{"x1": 429}
				case turn == 3:
					v.fail = map[string]int{"x1": 429, "x2": 429}
				default:
					v.fail = map[string]int{}
					restingUntil.Lock()
					for k := range restingUntil.m {
						restingUntil.m[k] = time.Now().Add(-time.Second)
					}
					restingUntil.Unlock()
				}
				msgs += `,{"role":"assistant","content":"yo"},{"role":"user","content":"more"}`
				got = append(got, ask("s1", msgs))
			}
			if turns := strings.Join(got, " | "); turns != c.turns {
				t.Errorf("the conversation went %s, want %s", turns, c.turns)
			}
			if fresh := ask("n1", `{"role":"user","content":"a"}`) + " " + ask("n2", `{"role":"user","content":"b"}`); fresh != c.fresh {
				t.Errorf("new conversations went %s, want %s", fresh, c.fresh)
			}
		})
	}
}
