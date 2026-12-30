package provider

import (
	"slices"
	"testing"
)

func TestServedNamesKeepCatalogOrder(t *testing.T) {
	p, q := &Provider{ID: "p"}, &Provider{ID: "q"}
	entries := []Entry{
		{Provider: p, Model: "m", ID: "p/m", Context: 1},
		{Provider: q, Model: "m", ID: "q/m", Context: 2},
		{Provider: p, Model: "p/m", ID: "p/p/m", Context: 3},
		{Provider: p, Model: "m", ID: "p/m", Context: 4},
		{Provider: p, Model: "p/m", ID: "p/p/m", Context: 5},
	}
	models := indexModels(entries)
	for name, want := range map[string][]int{
		"m": {1, 4}, "p/m": {1, 3, 4, 5}, "p/p/m": {3, 5}, "q/m": nil, "missing": nil,
	} {
		var got []int
		for e := range models.Named("p", name) {
			got = append(got, e.Context)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s windows %v, want %v", name, got, want)
		}
	}
	if e := models.Lookup("p", "p/m"); e == nil || e.Context != 3 {
		t.Errorf("exact model p/m: %v", e)
	}
	if n, _ := smallestWindow(entries, []Member{{Provider: *p, Model: "m"}}); n != 4 {
		t.Errorf("group's window %d, want last listing's 4", n)
	}
}
