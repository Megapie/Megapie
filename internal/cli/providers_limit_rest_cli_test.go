package cli

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestProviderRejectsLimitRest(t *testing.T) {
	groupsHome(t)
	if err := provider.Save(provider.Provider{ID: "openai", Name: "OpenAI", Preset: "openai", Key: "k", Chat: "https://api.openai.com/v1", Models: []string{"m"}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "openai", "nobody"} {
		for _, args := range [][]string{nil, {"both"}, {"quota"}, {"never"}, {"sometimes"}} {
			if _, err := printed(t, func() error { return providerCmd(append([]string{"provider", "limit-rest", id}, args...)) }); err == nil {
				t.Errorf("accepted limit-rest %s %q", id, args)
			}
		}
	}
	for _, id := range []string{"a", "openai"} {
		if p := mustFind(t, id); p.LimitRestOff || p.RateRestOff {
			t.Fatalf("changed %s", id)
		}
		if out, err := printed(t, func() error { return providerCmd([]string{"provider", id}) }); err != nil || strings.Contains(out, "limit-rest") {
			t.Errorf("provider %s: %v %s", id, err, out)
		}
	}
}
