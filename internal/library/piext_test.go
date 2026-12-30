package library

import (
	"path/filepath"
	"testing"
)

// piHome is the sandbox's own Pi's folder.
func piHome(t *testing.T) string {
	t.Helper()
	return filepath.Join(sandbox(t), ".pi", "agent")
}

func TestPiGlob(t *testing.T) {
	for _, c := range []struct {
		g, s string
		ok   bool
	}{
		{"*.js", "c.js", true},
		{"*.js", "extensions/c.js", false},
		{"extensions/**", "extensions/a/b.ts", true},
		{"**/b.ts", "extensions/a/b.ts", true},
		{"**/b.ts", "b.ts", true},
		{"extensions/?.ts", "extensions/a.ts", true},
		{"extensions/[ab].ts", "extensions/c.ts", false},
		{"a.ts", "xa.ts", false},
	} {
		if got := piGlob(c.g).MatchString(c.s); got != c.ok {
			t.Errorf("%q ~ %q = %v, want %v", c.g, c.s, got, c.ok)
		}
	}
}
