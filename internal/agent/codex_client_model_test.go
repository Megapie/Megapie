package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/edit"
)

func TestCodexClientDefaultKeepsConnection(t *testing.T) {
	for _, mode := range []string{"chatgpt", "api", "signed-out", "profile"} {
		t.Run(mode, func(t *testing.T) {
			auth := `{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`
			if mode == "signed-out" {
				auth = ""
			}
			start := "model_reasoning_effort = \"high\"\n"
			if mode == "profile" {
				start += "model = \"gpt-5.5\"\n"
			}
			home, read := codexHome(t, auth, start)
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			a := codex(home)
			switch mode {
			case "api":
				check(a.Apply("login", "api"))
			case "profile":
				check(a.Field("scope").Set("profile"))
				a = codex(home)
			}
			check(a.Connect())
			assertDefault := func(when string) {
				t.Helper()
				if !a.Wired() || a.Values()["model"] != "" || a.Drift() != nil {
					t.Errorf("%s: wired=%v model=%q drift=%v", when, a.Wired(), a.Values()["model"], a.Drift())
				}
				if _, ok := edit.GetTOMLTop(a.Path, "model"); ok {
					t.Errorf("%s: model key still set", when)
				}
				if mode == "chatgpt" {
					if !strings.Contains(read(), `openai_base_url = "`+codexGatewayURL()+`"`) {
						t.Errorf("%s: lost gateway", when)
					}
				} else {
					name, _ := edit.GetTOMLTop(a.Path, "model_catalog_json")
					if !strings.Contains(readFile(a.Path), `model_provider = "magpie"`) || filepath.Base(name) != "megapie-models.json" {
						t.Errorf("%s: provider or catalog missing", when)
					}
					if _, err := os.Stat(filepath.Join(home, ".codex", "megapie-models.json")); err != nil {
						t.Error(err)
					}
				}
				if mode == "profile" && read() != start {
					t.Errorf("%s: changed plain Codex config", when)
				}
			}
			assertDefault("connected")
			check(a.Pick("model", "fake/m1"))
			check(a.Pick("effort", "high"))
			if !a.Wired() || a.Values()["model"] != "fake/m1" {
				t.Fatal("explicit model not selected")
			}
			check(a.Pick("model", ""))
			assertDefault("client default")
			if a.Values()["effort"] != "high" {
				t.Error("reset the explicit reasoning effort")
			}
			a = codex(home)
			check(a.Sync())
			check(a.Reapply())
			assertDefault("reloaded")
			check(a.Pick("model", "fake/m1"))
			if a.Values()["model"] != "fake/m1" {
				t.Fatal("could not pick another model after returning to the client")
			}
			check(a.Field("model").Set(""))
			assertDefault("cleared through the field")
			check(a.Disconnect())
			if a.Wired() || strings.Contains(read(), "openai_base_url") || strings.Contains(read(), "model_providers.magpie") || strings.Contains(read(), "megapie-models.json") {
				t.Errorf("disconnect left a gateway route: %s", read())
			}
			if mode == "profile" {
				if _, err := os.Stat(a.Path); !os.IsNotExist(err) || read() != start {
					t.Errorf("profile disconnect: %v, config=%q", err, read())
				}
			}
			check(a.Connect())
			assertDefault("connected again")
		})
	}
}

func TestCodexClientLoginChangeKeepsDefault(t *testing.T) {
	home, read := codexHome(t, `{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`, "")
	a := codex(home)
	if err := a.Connect(); err != nil {
		t.Fatal(err)
	}
	for _, login := range []string{"api", "", "gateway", ""} {
		if err := a.Pick("login", login); err != nil {
			t.Fatal(err)
		}
		a = codex(home)
		if err := a.Sync(); err != nil {
			t.Fatal(err)
		}
		p, _ := edit.GetTOMLTop(a.Path, "model_provider")
		_, pinned := edit.GetTOMLTop(a.Path, "model")
		if !a.Wired() || pinned || a.Joined() != (login == "") || (p == codexID) != (login != "") || a.Drift() != nil {
			t.Fatalf("sign-in %q disconnected, changed models or kept the wrong route\n%s", login, read())
		}
	}
}

func TestCodexClientSelectionSurvivesConnect(t *testing.T) {
	for _, auth := range []string{`{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`, ""} {
		home, read := codexHome(t, auth, "model = \"gpt-5.5\"\n")
		a := codex(home)
		c, err := a.ConnectHow()
		if err != nil {
			t.Fatal(err)
		}
		if !a.Wired() || a.Values()["model"] != "gpt-5.5" || (c.How == "joined") != (auth != "") {
			t.Fatalf("on connect %v\n%s", c, read())
		}
		if err := a.Pick("model", "fake/m1"); err != nil {
			t.Fatal(err)
		}
		if err := a.Pick("model", ""); err != nil {
			t.Fatal(err)
		}
		if !a.Wired() || a.Values()["model"] != "" {
			t.Fatalf("client default\n%s", read())
		}
		if err := a.Disconnect(); err != nil {
			t.Fatal(err)
		}
		if a.Wired() || a.Values()["model"] != "gpt-5.5" {
			t.Fatalf("disconnect\n%s", read())
		}
	}
}

func TestCodexClientSelectionFollowsGateway(t *testing.T) {
	t.Setenv("MAGPIE_ADDR", "")
	for _, scope := range []string{"", "profile"} {
		for _, model := range []string{"", "m2"} {
			t.Run("scope="+scope+"/model="+model, func(t *testing.T) {
				home, _ := codexHome(t, "", "")
				setPort(t, 3591)
				if err := codex(home).Field("scope").Set(scope); err != nil {
					t.Fatal(err)
				}
				a := codex(home)
				if err := a.Pick("model", "fake/m1"); err != nil {
					t.Fatal(err)
				}
				if model == "" {
					if err := edit.DelTOMLTop(a.Path, "model"); err != nil {
						t.Fatal(err)
					}
				} else if err := edit.SetTOMLTop(a.Path, edit.KV{Path: "model", Value: model}); err != nil {
					t.Fatal(err)
				}
				a = codex(home)
				if err := a.Sync(); err != nil {
					t.Fatal(err)
				}
				if d := a.Drift(); d != nil {
					t.Fatalf("Codex changed the model while still connected: %+v", d)
				}
				if err := a.Reapply(); err != nil {
					t.Fatal(err)
				}
				setPort(t, 3592)
				if _, err := Rewire([]*Agent{a}); err != nil {
					t.Fatal(err)
				}
				cfg := readFile(a.Path)
				if !a.Wired() || a.Drift() != nil || a.Values()["model"] != model || !strings.Contains(cfg, "127.0.0.1:3592/v1") || strings.Contains(cfg, "127.0.0.1:3591") {
					t.Errorf("after gateway change: wired=%v model=%q drift=%v", a.Wired(), a.Values()["model"], a.Drift())
				}
				if err := a.Disconnect(); err != nil {
					t.Fatal(err)
				}
				if a.Wired() || strings.Contains(readFile(a.Path), "model_provider") || scope == "" && a.Values()["model"] != model {
					t.Error("disconnect lost the client selection or kept the provider")
				}
			})
		}
	}
}

func TestCodexClientSelectionAloneIsNotConnected(t *testing.T) {
	const original = "model = \"fake/m1\"\nmodel_reasoning_effort = \"high\"\n"
	home, read := codexHome(t, "", original)
	a := codex(home)
	if a.Wired() || a.Drift() != nil {
		t.Errorf("plain Codex mistaken for a managed route: %v", a.Drift())
	}
	if err := a.Pick("scope", "profile"); err != nil {
		t.Fatal(err)
	}
	p := codex(home)
	if err := p.Connect(); err != nil {
		t.Fatal(err)
	}
	if !p.Wired() || p.Values()["model"] != "" || read() != original {
		t.Fatalf("profile inherited by copying or changing the global config\n%s\n%s", read(), readFile(p.Path))
	}
	if err := p.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if read() != original {
		t.Fatalf("plain Codex changed\n%s", read())
	}
}

func TestCodexClientDefaultRestoresMatchingOriginal(t *testing.T) {
	home, read := codexHome(t, "", "model = \"fake/m1\"\n")
	a := codex(home)
	if err := a.Connect(); err != nil {
		t.Fatal(err)
	}
	if !a.Wired() || a.Values()["model"] != "fake/m1" {
		t.Fatalf("connect\n%s", read())
	}
	if err := a.Pick("model", ""); err != nil {
		t.Fatal(err)
	}
	if err := a.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if a.Wired() || a.Values()["model"] != "fake/m1" || strings.Contains(read(), "model_provider") {
		t.Fatalf("restore original\n%s", read())
	}
}

func TestCodexClientOwnProviderAndModel(t *testing.T) {
	const original = `model = "fake/m1"
model_provider = "magpie"

[model_providers.magpie]
name = "My provider"
base_url = "https://example.org/v1"
wire_api = "responses"
`
	home, read := codexHome(t, "", original)
	a := codex(home)
	if a.Wired() || a.Drift() != nil {
		t.Error("matching model and provider names claimed a client-owned route")
	}
	if err := a.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if read() != original {
		t.Error("disconnect changed a client-owned route")
	}
}
