package usage

import (
	"math"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

func TestSwappedCallAtDeepSeekPeak(t *testing.T) {
	pageHome(t)
	const model = "deepseek-flash"
	key := provider.KeyID("sk-half")
	if err := provider.Save(provider.Provider{
		ID: "deepseek", Name: "DeepSeek", Chat: "https://api.deepseek.com", Models: []string{model},
		Key: "sk-half", KeyPriceRates: map[string]float64{key: .5},
	}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetModelPrice("deepseek/"+model, &catalog.Price{Input: 2, Output: 8}); err != nil {
		t.Fatal(err)
	}
	price := NewPricer()
	start := time.Date(2026, 10, 29, 9, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	for _, tc := range []struct {
		at   time.Time
		want float64
	}{{start.Add(-time.Second), 5}, {start, 10}, {start.UTC(), 10}, {start.Add(3 * time.Hour), 5}} {
		r := Record{Time: tc.at, Provider: "deepseek", ProviderKeyID: key, Model: model, Served: "deepseek-v4-pro", Input: 1e6, Output: 1e6}
		if got := price([]Record{r}); got.Cost != tc.want || got.Unpriced != 0 {
			t.Errorf("at %v: $%v, want $%v", tc.at, got.Cost, tc.want)
		}
	}
}

// A call to a DeepSeek model billed by the hour is costed at the hour it
// was made, not the hour the page is read: double its off-peak list price
// at peak (Thursday 02:00 UTC), the list price off-peak (11:00) and on a
// weekend. A call at a flat tariff costs the same at every hour. Both the record's
// cost (Totals, Groups) and a packed gateway block's are.
func TestCostAtTheCallsHour(t *testing.T) {
	flash := catalog.Price{Input: 0.15, Output: 0.6, CacheRead: 0.003, Peak: catalog.PeakDeepSeek}
	other := catalog.Price{Input: 2, Output: 8, CacheRead: 0.2}
	peak := time.Date(2026, 10, 29, 2, 0, 0, 0, time.UTC)
	off := time.Date(2026, 10, 29, 11, 0, 0, 0, time.UTC)
	weekend := time.Date(2026, 10, 31, 2, 0, 0, 0, time.UTC)
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-12 }
	rec := func(at time.Time) Record {
		return Record{Time: at, Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000}
	}
	base := 0.15 + 0.6 + 0.003
	for _, c := range []struct {
		at   time.Time
		want float64
	}{{peak, 2 * base}, {off, base}, {weekend, base}, {time.Time{}, base}} {
		if got := rec(c.at).CostAt(flash); !near(got, c.want) {
			t.Errorf("deepseek at %v: %v, want %v", c.at, got, c.want)
		}
		if got := rec(c.at).CostAt(other); !near(got, 10.2) {
			t.Errorf("other at %v: %v, want 10.2", c.at, got)
		}
		set := flash
		set.Peak = ""
		if got := rec(c.at).CostAt(set); !near(got, base) {
			t.Errorf("set price at %v: %v, want %v", c.at, got, base)
		}
	}

	// a gateway block's rows, priced in one pass
	var raw rowChunk
	times := []time.Time{peak, off, weekend}
	for i := 0; i < logBlockRows; i++ {
		at := times[i%3]
		raw.add(Row{Record: Record{Time: at, Provider: "deepseek", Model: "deepseek-flash", Input: 1_000_000, Output: 1_000_000}}, "", int64(i), false)
		raw.add(Row{Record: Record{Time: at, Provider: "openai", Model: "gpt-6-astra", Input: 1_000_000, Output: 1_000_000}}, "", int64(i), false)
	}
	b := newBlockPricer(provider.Renames{}, func(r Record) callPrice {
		if r.Provider == "deepseek" {
			return callPrice{price: &flash}
		}
		return callPrice{price: &other}
	})
	c, _ := b.priceBlock(raw.pack())
	if c == nil {
		t.Fatal("no block")
	}
	for i := range c.Rows {
		r := c.row(i)
		want := 10.0
		if r.Input == 1_000_000 && c.Strings[c.Shapes[c.Rows[i].Shape][1]] == "deepseek" {
			want = 0.75
			if r.Time.Equal(peak) {
				want = 1.5
			}
		}
		if !near(r.Cost, want) {
			t.Fatalf("row %d (%s at %v): %v, want %v", i, c.Strings[c.Shapes[c.Rows[i].Shape][1]], r.Time, r.Cost, want)
		}
	}
}
