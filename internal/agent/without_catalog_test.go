package agent

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
)

// inFiles is the files under home that name MegaPie or its gateway.
func inFiles(t *testing.T, home string) (out []string) {
	t.Helper()
	for p, b := range homeFiles(t, home) {
		if strings.Contains(b, gateway.Addr()) || strings.Contains(b, magpieID) {
			out = append(out, p+":\n"+b)
		}
	}
	return out
}

// providers.json can't be read, so MegaPie knows none of its models. Agents
// connected to it read as not connected then: a sync wrote their lists of
// models empty, and a Disconnect, or an uninstall, said it was done with the
// gateway's address and key still in their files.
func TestDisconnectWhileProvidersCantBeRead(t *testing.T) {
	codexHome(t, "", "")
	cases := switchedAwayCases()
	own := map[string]bool{}
	for _, c := range cases {
		own[c.id] = true
	}
	for _, a := range All() {
		if len(a.Fields) > 0 && a.Native == nil && a.Launch == nil && !own[a.ID] {
			cases = append(cases, switchedAway{id: a.ID})
		}
	}
	for _, c := range cases {
		t.Run(c.name(), func(t *testing.T) {
			home, a := c.home(t)
			was := a.Values()
			if err := a.Connect(); (err != nil || !a.Wired()) && c.files == nil {
				t.Skipf("not to be connected in an empty home: %v", err)
			} else if err != nil || !a.Wired() {
				t.Fatalf("not on MegaPie after Connect: %v", err)
			}
			on := homeFiles(t, home)
			writeFile(t, provider.Path(), "oops {")
			SyncCatalog()
			if now := homeFiles(t, home); !reflect.DeepEqual(now, on) {
				t.Errorf("a sync wrote its files:\n%v\nwere\n%v", now, on)
			}
			if err := a.Disconnect(); err != nil {
				t.Fatal(err)
			}
			left := inFiles(t, home)
			if now := a.Values(); a.Connected() || len(left) > 0 || !reflect.DeepEqual(now, was) {
				t.Errorf("disconnected, it reads as connected: %v; it is on %v, was on %v; left of MegaPie: %s", a.Connected(), now, was, strings.Join(left, "\n"))
			}
		})
	}
}

// The provider of the model an agent is on is removed, and the user picks
// another of MegaPie's: what MegaPie itself had written was then kept as what
// the user had before, and a Disconnect put that back.
func TestAnotherModelPickedOnceTheProviderIsRemoved(t *testing.T) {
	for _, c := range append(switchedAwayCases(),
		switchedAway{id: "empryo", files: map[string]string{"config.json": `{"defaultModel": "mine/big", "providers": [{"id": "mine", "baseURL": "https://mine.example/v1"}]}`}},
		switchedAway{id: "nanobot", files: map[string]string{"config.json": `{"agents": {"defaults": {"provider": "mine", "model": "big", "contextWindowTokens": 65536}}, "providers": {"mine": {"apiKey": "sk-mine"}}}`}},
		switchedAway{id: "qoder", files: map[string]string{"settings.json": `{"model": {"name": "auto"}, "theme": "dark"}`}},
		switchedAway{id: "qoder-cn", files: map[string]string{"settings.json": `{"model": {"name": "auto"}, "theme": "dark"}`}},
	) {
		t.Run(c.name(), func(t *testing.T) {
			home, a := c.home(t)
			was := a.Values()
			if err := a.Connect(); err != nil {
				t.Fatal(err)
			}
			if err := provider.Save(provider.Provider{ID: "other", Name: "Other", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m2"}}); err != nil {
				t.Fatal(err)
			}
			if err := provider.Delete("fake"); err != nil {
				t.Fatal(err)
			}
			v, err := a.Spell("model", "other/m2")
			if err != nil {
				t.Fatal(err)
			}
			if err := a.Pick("model", v); err != nil || a.Values()["model"] != v {
				t.Fatalf("on %q, want %q: %v", a.Values()["model"], v, err)
			}
			if err := a.Disconnect(); err != nil {
				t.Fatal(err)
			}
			if now, left := a.Values(), inFiles(t, home); len(left) > 0 || !reflect.DeepEqual(now, was) {
				t.Errorf("disconnected, it is on %v, was on %v; left of MegaPie: %s", now, was, strings.Join(left, "\n"))
			}
		})
	}
}

// A model of the user's own, at an endpoint of theirs, can have the name of
// one of MegaPie's. The agent read as connected without ever being so, and
// uninstalling MegaPie took the user's model out, as did a Disconnect once it
// had been connected.
func TestAnOwnModelNamedAsOneOfMegaPies(t *testing.T) {
	for _, c := range []switchedAway{
		{id: "claude", files: map[string]string{"settings.json": `{"model": "fake/m1", "env": {"ANTHROPIC_BASE_URL": "https://mine.example", "ANTHROPIC_AUTH_TOKEN": "sk-mine", "ANTHROPIC_DEFAULT_OPUS_MODEL": "fake/m1"}}`}},
		{id: "cc-haha", files: map[string]string{"providers.json": stringified(`{"schemaVersion": 11, "activeId": "mine", "providers": [{"id": "mine", "presetId": "custom", "baseUrl": "https://mine.example", "models": {"main": "fake/m1"}}]}`)}},
	} {
		t.Run(c.name(), func(t *testing.T) {
			home, a := c.home(t)
			was := homeSays(t, home)
			if a.Connected() {
				t.Error("reads as connected to MegaPie")
			}
			for _, do := range []func() error{a.Disconnect, a.Connect, a.Disconnect} {
				if err := do(); err != nil {
					t.Fatal(err)
				}
			}
			now := homeSays(t, home)
			for p, had := range was {
				if !reflect.DeepEqual(now[p], had) {
					t.Errorf("%s says\n%v\nwant what the user had\n%v", p, now[p], had)
				}
			}
		})
	}
}

// The endpoint and key Claude Code had come back at a Disconnect, whatever
// has become of MegaPie's models, its address and Claude Code's own model
// since it was connected.
func TestClaudeDisconnectPutsItsEndpointBack(t *testing.T) {
	c := switchedAway{id: "claude", files: map[string]string{
		"settings.json": `{"model": "opus", "env": {"ANTHROPIC_BASE_URL": "https://mine.example", "ANTHROPIC_AUTH_TOKEN": "sk-mine", "ANTHROPIC_DEFAULT_OPUS_MODEL": "claude-opus-4-8"}}`,
	}}
	for _, since := range []struct {
		name, model string // the model it is on once disconnected
		do          func(t *testing.T, a *Agent)
	}{
		{"providers.json can't be read", "opus", func(t *testing.T, _ *Agent) { writeFile(t, provider.Path(), "oops {") }},
		{"the gateway has moved", "opus", func(t *testing.T, _ *Agent) { t.Setenv("MAGPIE_ADDR", "127.0.0.1:43999") }},
		{"a model of its own was picked in it", "claude-haiku-4-5", func(t *testing.T, a *Agent) {
			if err := edit.SetJSON(a.Path, edit.KV{Path: "model", Value: "claude-haiku-4-5"}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(since.name, func(t *testing.T) {
			home, a := c.home(t)
			settings, _ := filepath.Rel(home, a.Path)
			want := homeSays(t, home)[settings].(map[string]any)
			want["model"] = since.model
			if err := a.Connect(); err != nil {
				t.Fatal(err)
			}
			since.do(t, a)
			if err := a.Disconnect(); err != nil {
				t.Fatal(err)
			}
			if now := homeSays(t, home)[settings]; !reflect.DeepEqual(now, want) {
				t.Errorf("%s says\n%v\nwant\n%v", settings, now, want)
			}
		})
	}
}

func TestCcHahaKeepsEditedOrder(t *testing.T) {
	c := switchedAway{id: "cc-haha", files: map[string]string{"providers.json": stringified(`{"schemaVersion":11,"activeId":"mine","providers":[{"id":"mine","presetId":"custom","models":{"main":"m"}}]}`)}}
	home, a := c.home(t)
	if err := a.Connect(); err != nil {
		t.Fatal(err)
	}
	order := []string{"claude-official", "mine"}
	if err := edit.SetJSON(a.Path, edit.KV{Path: "providerOrder", Value: order}); err != nil {
		t.Fatal(err)
	}
	if err := a.Disconnect(); err != nil {
		t.Fatal(err)
	}
	path, err := filepath.Rel(home, a.Path)
	if err != nil {
		t.Fatal(err)
	}
	if got := homeSays(t, home)[path].(map[string]any)["providerOrder"]; !reflect.DeepEqual(got, []any{"claude-official", "mine"}) {
		t.Fatalf("order after disconnect: %v", got)
	}
}

func TestPickThenSwitchAway(t *testing.T) {
	t.Run("NextAI", func(t *testing.T) {
		home, path := nextaiSandbox(t, nextaiUser)
		a := nextai(home, filepath.Join(home, ".config"))
		if err := a.Pick("model", "relay/glm-4.6"); err != nil {
			t.Fatal(err)
		}
		if err := edit.SetJSON(path, edit.KV{Path: "provider", Value: "Ollama"}); err != nil {
			t.Fatal(err)
		}
		if a.Wired() || !a.Connected() {
			t.Error("NextAI should be off the gateway with a connection to remove")
		}
		if err := a.Disconnect(); err != nil {
			t.Fatal(err)
		}
		got := homeSays(t, home)
		rel, err := filepath.Rel(home, path)
		if err != nil {
			t.Fatal(err)
		}
		cfg := got[rel].(map[string]any)
		if cfg["provider"] != "Ollama" || cfg["apiKeys"] != "sk-a,sk-b" || cfg["apiURL"] != "https://api.deepseek.com" {
			t.Errorf("after disconnect: %v", cfg)
		}
	})
	t.Run("DeepTutor", func(t *testing.T) {
		home, path := deeptutorSandbox(t, deeptutorUser)
		a := deeptutorAgent(home)
		if err := a.Pick("model", "relay/glm-4.6"); err != nil {
			t.Fatal(err)
		}
		if err := edit.SetJSON(path, edit.KV{Path: "services.llm.active_profile_id", Value: "llm-profile-ds"}, edit.KV{Path: "services.llm.active_model_id", Value: "llm-model-ds-r"}); err != nil {
			t.Fatal(err)
		}
		if a.Wired() || !a.Connected() {
			t.Error("DeepTutor should be off the gateway with a connection to remove")
		}
		if err := a.Disconnect(); err != nil {
			t.Fatal(err)
		}
		raw, ok := edit.GetJSONRaw(path, "services.llm")
		if !ok || strings.Contains(raw, deeptutorProfile) || !strings.Contains(raw, "llm-model-ds-r") {
			t.Errorf("wrong profile after disconnect: %s", raw)
		}
	})
}
