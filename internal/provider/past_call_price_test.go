package provider

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
)

// A past call is priced as the model it went out as, whatever its id lists
// now: at its maker's price once its provider is gone, at the rate of the
// hours set for the model once the user lists it by another id, and at what a
// plugin lists it at where the plugin sent its vendor a variant of it.
func TestPastCallPricedAsItWentOut(t *testing.T) {
	useCatalog(t, `{"openai":{"id":"openai","models":{
	  "cheap":{"id":"cheap","cost":{"input":1,"output":1}},
	  "dear":{"id":"dear","cost":{"input":100,"output":100}}}}}`)
	t.Setenv("MAGPIE_BUN", "")
	if err := os.MkdirAll(settings.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"plugins.json":     `{"plugins":[{"spec":"bench"}]}`,
		"plugin-auth.json": `{"bench":{"type":"api","key":"bench-key-1234"}}`,
	} {
		if err := os.WriteFile(filepath.Join(settings.Dir(), name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plugin.UseCached([]plugin.Provider{{ID: "bench", Spec: "bench", Name: "Bench",
		Methods:  []plugin.Method{{Type: "api", Label: "API key"}},
		Accounts: []plugin.Account{{Key: "bench", Type: "api"}},
		Models: listedModels(t, `[
		  {"id":"house-one","cost":{"input":5,"output":6}},
		  {"id":"house-two","cost":{"input":70,"output":80}}]`)}})
	t.Cleanup(func() { plugin.UseCached(nil) })
	if err := Save(Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "https://relay.example/v1", Models: []string{"cheap", "dear"},
		RateWindows: []RateWindow{{Rate: 0.5, Models: []string{"cheap"}}}}); err != nil {
		t.Fatal(err)
	}
	setID(t, "relay/cheap", "fast")
	setID(t, "relay/fast", "quick")
	s := settings.Load()
	s.ModelIDs["bench/mine"] = "house-two"
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		call PriceQuery
		in   float64
		rate float64
	}{
		{"its provider gone", PriceQuery{ProviderID: "gone", Model: "fast", Wire: "cheap"}, 1, 0},
		{"listed by another id since, in its hours", PriceQuery{ProviderID: "relay", Model: "fast", Wire: "cheap"}, 1, 0.5},
		{"listed by its own id then", PriceQuery{ProviderID: "relay", Model: "cheap"}, 1, 0.5},
		{"the other model, in none", PriceQuery{ProviderID: "relay", Model: "dear"}, 100, 0},
		{"a plugin's variant of the model asked for", PriceQuery{ProviderID: "bench", Model: "house-one", Wire: "vendor-deployment"}, 5, 0},
		{"a plugin's variant of a model listed by an id given away since", PriceQuery{ProviderID: "bench", Model: "mine", Wire: "house-one-high"}, 5, 0},
	} {
		pr, ok, ws := BaseCallPriceIn(settings.Ref(), c.call)
		rate := 0.0
		if len(ws) > 0 {
			rate = ws[0].Rate
		}
		if !ok || pr.Input != c.in || rate != c.rate {
			t.Errorf("%s: $%v in (%v) at rate %v, want $%v at %v", c.name, pr.Input, ok, rate, c.in, c.rate)
		}
	}
}
