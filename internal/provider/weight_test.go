package provider

import (
	"testing"
)

// Tenths that don't go with the whole part beside them were left there by
// an older magpie, which keeps only the field it knows: its edit wins.
func TestWeightEditedByAnOlderMagpie(t *testing.T) {
	for _, c := range []struct {
		whole, tenths int
		want          float64
	}{
		{0, 0, 1}, {3, 0, 3}, {0, 5, 0.5}, {1, 5, 0.5}, {0, 15, 1.5}, {2, 25, 2.5}, {999, 9999, 999.9},
		{4, 25, 4}, {2, 5, 2}, {0, 25, 1}, // set to 4, to 2 and back to 1 there
		{2, 20, 2}, {0, -5, 1}, {1000, 10005, 1000}, {-3, 0, 1}, // not a decimal, or out of range
	} {
		if got := joinWeight(c.whole, c.tenths); got != c.want {
			t.Errorf("%d with %d tenths weighs %v, want %v", c.whole, c.tenths, got, c.want)
		}
	}
	for _, w := range []float64{0.1, 0.5, 0.9, 1, 1.1, 2, 2.5, 29.7, 999.9, 1000} {
		if got := joinWeight(splitWeight(w)); got != w {
			t.Errorf("%v is kept as %v", w, got)
		}
	}
}

// A copy without keys (a sync, a restore) leaves this computer's keys as
// they are, each at its weight.
func TestKeylessCopyKeepsDecimalWeights(t *testing.T) {
	here := Provider{ID: "wk", Key: "sk-one", KeyWeight: 2, KeyWeightTenths: 25, Keys: []KeyAccount{{Key: "sk-two", WeightTenths: 5}}}
	p := KeepSecrets(Provider{ID: "wk"}, here, true)
	first, second := joinWeight(p.KeyWeight, p.KeyWeightTenths), joinWeight(p.Keys[0].Weight, p.Keys[0].WeightTenths)
	if first != 2.5 || second != 0.5 {
		t.Fatalf("the keys weigh %v and %v, want 2.5 and 0.5", first, second)
	}
}
