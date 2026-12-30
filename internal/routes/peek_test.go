package routes

import (
	"slices"
	"testing"
)

func TestPeekMovesNothing(t *testing.T) {
	Forget()
	t.Cleanup(func() { Forget() })
	seats := []Seat{{Key: "a", Known: true}, {Key: "b", Known: true}, {Key: "c", Known: true}}

	// Rotate: peeking again and again shows the same start, the request
	// after them starts there
	Apply(Rotate, "rot", seats)
	for range 4 {
		if got := Apply(Rotate, Peek("rot"), seats); !slices.Equal(got, []int{1, 2, 0}) {
			t.Fatalf("rotate peek: %v", got)
		}
	}
	if got := Apply(Rotate, "rot", seats); !slices.Equal(got, []int{1, 2, 0}) {
		t.Fatalf("rotate after peeks: %v, want the turn the peek showed", got)
	}
}
