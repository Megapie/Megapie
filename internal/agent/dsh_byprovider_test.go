package agent

import (
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/legacy"
	"github.com/yetone/magpie/internal/provider"
)

// dshByProvider is a profile of dsh as Magpie wrote it with the provider's
// name before its models' (written by a run of 126bcefcf, its display fields
// left out): a route a provider, relay's on Chat, which every model of it
// takes.
const dshByProvider = "# Your patch layer for this dsh profile.\n" + dshMineRow +
	`      magpie-by-deepseek:
        apiKeyEnv: MAGPIE_GATEWAY_KEY
        api: openai-completions
        baseURL: http://127.0.0.1:3425/v1
        models:
          - id: deepseek/pro
          - id: deepseek/flash
      magpie-by-resp--responses:
        apiKeyEnv: MAGPIE_GATEWAY_KEY
        api: openai-responses
        baseURL: http://127.0.0.1:3425/v1
        models:
          - id: resp/gpt-5.5
      magpie-by-relay:
        apiKeyEnv: MAGPIE_GATEWAY_KEY
        api: openai-completions
        baseURL: http://127.0.0.1:3425/v1
        models:
          - id: relay/claude-sonnet-5
          - id: relay/glm-5.3
- id: agent-default-model # magpie
  config:
    provider: magpie-by-relay
    model: "relay/claude-sonnet-5"
`

// MegaPie writes dsh a route a protocol. Those Magpie wrote a provider at a
// time give way to them, each model on the route of its own protocol and the
// start with its model: at a round while the agents have the old name, and
// at the move off it.
func TestDshRoutesByProviderGiveWay(t *testing.T) {
	for name, round := range map[string]bool{"moved at once": false, "after a round": true} {
		t.Run(name, func(t *testing.T) {
			home, dir, web := dshProtocolHome(t)
			dshKeyFixture(dir)
			if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "http://127.0.0.1:1/v1", Anthropic: "http://127.0.0.1:1", Models: []string{"claude-sonnet-5", "glm-5.3"}}); err != nil {
				t.Fatal(err)
			}
			if err := catalog.SaveLive("relay", "http://127.0.0.1:1/v1", []catalog.Model{{ID: "claude-sonnet-5"}, {ID: "glm-5.3"}}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(web, []byte(dshByProvider), 0o644); err != nil {
				t.Fatal(err)
			}
			record("dsh", "model", "magpie/relay/claude-sonnet-5")
			check := func(id string) {
				t.Helper()
				b, _ := os.ReadFile(web)
				ps := dshPiProviders(t, web)
				if got, want := slices.Sorted(maps.Keys(ps)), []string{id, id + "-anthropic", id + "-responses", "mine"}; !slices.Equal(got, slices.Sorted(slices.Values(want))) {
					t.Fatalf("routes %v, want %v:\n%s", got, want, b)
				}
				for model, route := range map[string]string{
					"deepseek/pro": id, "deepseek/flash": id, "relay/glm-5.3": id,
					"resp/gpt-5.5":          id + "-responses",
					"relay/claude-sonnet-5": id + "-anthropic",
				} {
					if !slices.Contains(dshRouteModelIDs(ps[route]), model) {
						t.Errorf("%s isn't on %s:\n%s", model, route, b)
					}
				}
				if !strings.Contains(string(b), "    provider: "+id+"-anthropic\n    model: \"relay/claude-sonnet-5\"\n") {
					t.Errorf("the start isn't on its model's route:\n%s", b)
				}
				a := dsh(home)
				if got := a.Field("model").Get(); got != id+"/relay/claude-sonnet-5" || !a.Wired() || a.Check() != "" {
					t.Errorf("reads as %q, connected %v, check %q", got, a.Wired(), a.Check())
				}
			}
			if round {
				func() {
					defer useID(legacy.Agents)()
					if err := dsh(home).Sync(); err != nil {
						t.Fatal(err)
					}
					check(legacy.Agents)
				}()
			}
			TakeNames()
			if moved, _, waiting := StartNames(); !slices.Equal(moved, []string{"DeepSeek Harness"}) || len(waiting) > 0 {
				t.Fatalf("moved %v, left %v", moved, waiting)
			}
			check(magpieID)
		})
	}
}
