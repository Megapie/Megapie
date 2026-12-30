package cli

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// `magpie provider listed` has the editor's three choices (#2105), says the
// one in use when given none, and refuses another word with nothing saved.
func TestProviderListedThreeWays(t *testing.T) {
	groupsHome(t)
	catalog.Changed = nil // no agent's files are rewritten here
	for _, c := range []struct {
		word         string
		unlist, hide bool
		says         string
	}{
		{"ungrouped", false, true, "but for those a listed routing group has"},
		{"no", true, false, "serves only through routing groups"},
		{"ungrouped", false, true, "but for those a listed routing group has"},
		{"yes", false, false, "its models are listed"},
	} {
		for _, args := range [][]string{{"provider", "listed", "a", c.word}, {"provider", "listed", "a"}} {
			out, err := runOut(t, args...)
			if err != nil || !strings.Contains(out, c.says) {
				t.Errorf("%v: %q, %v; want %q", args, out, err, c.says)
			}
			if c.word == "yes" && strings.Contains(out, "but for") {
				t.Errorf("%v: %q", args, out)
			}
		}
		if p, err := provider.Find("a"); err != nil || p.Unlisted != c.unlist || p.HideGrouped != c.hide {
			t.Errorf("%s saved unlisted %v, hideGrouped %v, %v", c.word, p.Unlisted, p.HideGrouped, err)
		}
	}
	for _, args := range [][]string{{"a", "grouped"}, {"a", "--help-me"}, {}, {"a", "no", "x"}} {
		if _, err := runOut(t, append([]string{"provider", "listed"}, args...)...); err == nil {
			t.Errorf("%v is taken", args)
		}
	}
	if p, _ := provider.Find("a"); p.Unlisted || p.HideGrouped {
		t.Errorf("a refused word was saved: %+v", p)
	}
}
