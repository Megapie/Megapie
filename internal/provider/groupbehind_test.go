package provider

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// Which edits of a group put another ahead of a member, so that the
// conversation it answers is routed anew at its next turn (BehindAt), and
// which leave it, and the prompt cache it would pay for again, alone.
func TestBehindAt(t *testing.T) {
	then, now := time.Unix(1000, 0), time.Unix(2000, 0)
	for _, c := range []struct {
		name       string
		was, g     Group
		now, still string // the members stamped now, and those whose time stays
	}{
		{"another moved ahead", Group{Members: []string{"a/x", "b/x"}}, Group{Members: []string{"b/x", "a/x"}}, "a/x", ""},
		{"moved to the front of all", Group{Members: []string{"a/x", "b/x", "c/x"}}, Group{Members: []string{"b/x", "a/x", "c/x"}}, "a/x c/x", ""},
		{"swapped behind the first", Group{Members: []string{"a/x", "b/x", "c/x"}}, Group{Members: []string{"a/x", "c/x", "b/x"}}, "b/x", ""},
		{"added first", Group{Members: []string{"a/x", "b/x"}}, Group{Members: []string{"c/x", "a/x", "b/x"}}, "a/x b/x", ""},
		{"added between", Group{Members: []string{"a/x", "b/x"}}, Group{Members: []string{"a/x", "c/x", "b/x"}}, "b/x", ""},
		{"added last", Group{Members: []string{"a/x", "b/x"}}, Group{Members: []string{"a/x", "b/x", "c/x"}}, "", ""},
		{"one ahead taken out", Group{Members: []string{"a/x", "b/x"}}, Group{Members: []string{"b/x"}}, "", ""},
		{"one ahead replaced", Group{Members: []string{"a/x", "b/x"}}, Group{Members: []string{"c/x", "b/x"}}, "b/x", ""},
		{"one ahead at another effort", Group{Members: []string{"a/x", "b/x"}}, Group{Members: []string{"a/x:high", "b/x"}}, "", ""},
		{"its own effort", Group{Members: []string{"a/x", "b/x"}}, Group{Members: []string{"a/x", "b/x:high"}}, "", ""},
		{"one ahead on another account", Group{Members: []string{"a/x#one", "b/x"}}, Group{Members: []string{"a/x#two", "b/x"}}, "b/x", ""},
		{"one ahead switched on", Group{Members: []string{"a/x", "b/x"}, Off: []string{"a/x"}}, Group{Members: []string{"a/x", "b/x"}}, "b/x", ""},
		{"one ahead switched off", Group{Members: []string{"a/x", "b/x"}}, Group{Members: []string{"a/x", "b/x"}, Off: []string{"a/x"}}, "", ""},
		{"named otherwise", Group{Name: "A", Members: []string{"a/x", "b/x"}}, Group{Name: "B", Members: []string{"a/x", "b/x"}}, "", ""},
		{"a time kept", Group{Members: []string{"a/x", "b/x"}, BehindAt: map[string]time.Time{"b/x": then}}, Group{Members: []string{"a/x", "b/x:low", "c/x"}}, "", "b/x:low"},
		{"a time gone with its member", Group{Members: []string{"a/x", "b/x"}, BehindAt: map[string]time.Time{"b/x": then}}, Group{Members: []string{"a/x"}}, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			entries := []Entry{{ID: "a/x"}, {ID: "b/x"}, {ID: "c/x"}}
			var stamped, kept []string
			for m, at := range behindAt(entries, c.was, c.g, now) {
				if at.Equal(now) {
					stamped = append(stamped, m)
				} else if at.Equal(then) {
					kept = append(kept, m)
				}
			}
			slices.Sort(stamped)
			if got, still := strings.Join(stamped, " "), strings.Join(kept, " "); got != c.now || still != c.still {
				t.Fatalf("stamped %q, kept %q; want %q and %q", got, still, c.now, c.still)
			}
		})
	}
}
