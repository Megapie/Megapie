package settings

import "testing"

// MoveModel moves every per-model setting but ModelIDs to the new key,
// and keeps one the user already has there.
func TestMoveModelKeepsTheUsersOwn(t *testing.T) {
	s := Settings{
		ModelNames:   map[string]string{"r/old": "Old", "r/new": "Mine"},
		ModelOutputs: map[string]int{"r/old": 8000},
		ModelIDs:     map[string]string{"r/old": "x"},
	}
	if !s.MoveModel("r/old", "r/new") {
		t.Fatal("nothing moved")
	}
	if s.ModelNames["r/new"] != "Mine" || s.ModelNames["r/old"] != "Old" {
		t.Errorf("names %v", s.ModelNames)
	}
	if s.ModelOutputs["r/new"] != 8000 || len(s.ModelOutputs) != 1 {
		t.Errorf("outputs %v", s.ModelOutputs)
	}
	if s.ModelIDs["r/old"] != "x" {
		t.Errorf("ids %v", s.ModelIDs)
	}
}
