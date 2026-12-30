package provider

import (
	"testing"
)

// A Copilot account renamed on GitHub keeps its weight under its new name.
func TestAccountWeightMovesWithRename(t *testing.T) {
	signIn(t)
	if err := Save(Provider{ID: "copilot", Name: "Copilot", Account: &Account{}, AccountWeights: map[string]int{"old": 3}, AccountWeightTenths: map[string]int{"old": 35}}); err != nil {
		t.Fatal(err)
	}
	if err := moveAccountSettings("copilot", map[string]string{"Old": "New"}); err != nil {
		t.Fatal(err)
	}
	f, err := read()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range f.Providers {
		if p.ID == "copilot" {
			found = true
			if w := joinWeights(p.AccountWeights, p.AccountWeightTenths); len(w) != 1 || w["new"] != 3.5 {
				t.Fatalf("weights after the rename %v %v", p.AccountWeights, p.AccountWeightTenths)
			}
		}
	}
	if !found {
		t.Fatal("copilot not saved")
	}
}
