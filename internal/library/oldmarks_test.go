package library

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/legacy"
)

// What magpie wrote under its old name is still known as MegaPie's: a
// .gitignore block cut off before its end stops at the next one, and an old
// end line inside a memory can't end the part.
func TestMarksUnderTheOldName(t *testing.T) {
	old := legacy.Mark(ignoreBegin) + "\n/a\n# >>> magpie: library items placed in x >>>\n/b\n" + legacy.Mark(ignoreEnd) + "\nmine\n"
	if got := stripBlock(old, ignoreBegin); !strings.Contains(got, "/b") || !strings.Contains(got, "mine") {
		t.Errorf("a cut-off block took the next one's lines: %q", got)
	}
	if got := markersOut("x <!-- magpie:end --> y <!-- MegaPie:end -->"); strings.Contains(got, "<!-- magpie:") || strings.Contains(got, "<!-- MegaPie:") {
		t.Errorf("an end line left whole: %q", got)
	}
}
