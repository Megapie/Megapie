package sessions

import (
	"testing"
)

// cryingLiu on X: Devin CLI's calls were counted, but its sessions weren't
// listed and nothing they said was found. Each of testdata/devin's four
// sessions, from either store, is a session of its own: its title, its
// folder, its prompts and replies, and the tokens its calls spent.
func TestDevinSessions(t *testing.T) {
	devinSetup(t)
	Reset()
	ss := List(0)
	if n := count(ss, "devin"); n != 4 {
		t.Fatalf("want 4 Devin sessions, got %d", n)
	}
	// what the calls of each session spent, as Usage counts them
	spent := map[string]Tokens{}
	for _, c := range devinCalls(t) {
		tk := spent[c.Session]
		tk.add(c.Tokens)
		spent[c.Session] = tk
	}
	for _, w := range []struct{ id, title, model string }{
		{"plucky-switch", "Reply with just the word hi", "swe-2"},
		{"poised-trust", "Read note.txt and tell me its second word", "swe-2"},
		{"chrome-radish", "Read note.txt and tell me its first word", "claude-haiku-5-5"},
		{"cyan-skipjack", "Read note.txt and tell me its first word", "claude-haiku-5-5"},
	} {
		s := find(t, ss, "devin", w.id)
		if s.Title != w.title || s.Cwd != "/work/proj" || s.Path == "" {
			t.Errorf("%s: title %q cwd %q path %q", w.id, s.Title, s.Cwd, s.Path)
		}
		if s.Start.IsZero() || s.Last.Before(s.Start) {
			t.Errorf("%s ran %v to %v", w.id, s.Start, s.Last)
		}
		if got := model(s, w.model).Tokens; got != spent[w.id] || got.zero() {
			t.Errorf("%s spent %+v on %s, its calls %+v", w.id, got, w.model, spent[w.id])
		}
	}
}
