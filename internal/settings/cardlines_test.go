package settings

import "testing"

func TestCardLinesAreThisComputers(t *testing.T) {
	hidden := Settings{NoNameLinks: true}
	lines := func(s Settings) []bool {
		return []bool{s.NoNameLinks}
	}
	from := hidden
	from.KeepOwn(Settings{})
	if from.NoNameLinks {
		t.Fatalf("another computer's hide came in: %v", lines(from))
	}
	from = Settings{}
	from.KeepOwn(hidden)
	if !from.NoNameLinks {
		t.Fatalf("this computer's hide was lost: %v", lines(from))
	}
}
