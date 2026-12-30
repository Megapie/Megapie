package gui

import (
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gui/internal/uitest"
)

// Settings can turn the menu bar's logos off (Jevin on Discord: the small
// logos make it look worse): each cell is then its windows alone, with no
// logo nor letter to draw, the rows as they were.
func TestTrayPlain(t *testing.T) {
	cells, _, _ := TrayCardsView("en", uitest.TrayCards(), time.Now(), nil)
	plain := TrayPlain(cells)
	if len(plain) != len(cells) {
		t.Fatalf("%d cells, want %d", len(plain), len(cells))
	}
	for i, c := range plain {
		if !c.Plain || c.Icon != nil || c.Mono || c.Letter != "" || !slices.Equal(c.Rows, cells[i].Rows) {
			t.Errorf("cell %d: %+v", i, c)
		}
		// the cells as drawn with logos are left as they were
		if cells[i].Plain || len(cells[i].Icon) == 0 {
			t.Errorf("cell %d with logos changed: plain %v icon %d bytes", i, cells[i].Plain, len(cells[i].Icon))
		}
	}
	if TrayPlain(nil) == nil || len(TrayPlain(nil)) != 0 {
		t.Errorf("no cells: %+v", TrayPlain(nil))
	}
}
