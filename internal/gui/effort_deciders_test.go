package gui

import (
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestProvidersOfferDeciders(t *testing.T) {
	sandboxHome(t)
	for _, p := range []provider.Provider{
		{ID: "relay", Name: "Relay", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m"}},
		{ID: "vercel", Name: "Vercel AI Gateway", Preset: "vercel", Key: "k", Chat: "http://127.0.0.1:1/v1", Decide: "http://127.0.0.1:1/v1/decisions"},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(rs []modelRef) []string {
		out := []string{}
		for _, r := range rs {
			out = append(out, r.ID)
		}
		return out
	}
	page := ids(providersState().Deciders)
	if !slices.Contains(page, "vercel/"+provider.JevLatest) {
		t.Fatalf("missing Jev: %v", page)
	}
	for _, r := range providersState().Deciders {
		if r.Provider == "" || r.PName == "" || r.ID[:len(r.Provider)+1] != r.Provider+"/" {
			t.Fatalf("a decider the page can't name: %+v", r)
		}
	}
}
