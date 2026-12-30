package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/sessions"
)

func codexHome(t *testing.T, auth, config string) (home string, read func() string) {
	t.Helper()
	return codexHomeAt(t, t.TempDir(), auth, config)
}

// codexHomeAt is codexHome in a folder the test made itself.
func codexHomeAt(t *testing.T, home, auth, config string) (_ string, read func() string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	// an app's data on Linux (Grok App's, #1668)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("CODEX_HOME", "")
	t.Setenv("HANA_HOME", "")
	// folders an agent's own variable moves out of the sandbox home
	t.Setenv("OPENCODE_CONFIG_DIR", "")
	t.Setenv("OPENCHAMBER_DATA_DIR", "")
	t.Setenv("MIMOCODE_HOME", "")
	t.Setenv("DEVECO_CONFIG_DIR", "")
	t.Setenv("MINIMAX_DATA_DIR", "")
	// Windows' own folders too: Claude Desktop's are in LOCALAPPDATA
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	// Moving Codex threads queues an async session cache save under HOME;
	// drain it before TempDir removes the directory (#7801).
	t.Cleanup(sessions.Saved)
	noKeychain(t)
	usedUp := codexUsedUp
	codexUsedUp = func() bool { return false }
	t.Cleanup(func() { codexUsedUp = usedUp })
	dir := filepath.Join(home, ".codex")
	os.MkdirAll(dir, 0o755)
	if auth != "" {
		os.WriteFile(filepath.Join(dir, "auth.json"), []byte(auth), 0o600)
	}
	os.WriteFile(filepath.Join(dir, "config.toml"), []byte(config), 0o644)
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	return home, func() string {
		b, _ := os.ReadFile(filepath.Join(dir, "config.toml"))
		return string(b)
	}
}

// Signed in, a magpie model points Codex's built-in OpenAI provider at
// magpie and leaves the provider as it is; one of Codex's own models takes
// the base URL away again and brings back what was there. magpie's provider
// table is written all the same, for threads started on it.
func TestCodexSignedInRoutesByBaseURL(t *testing.T) {
	home, read := codexHome(t, `{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`,
		"model = \"gpt-5.5\"\nmodel_reasoning_effort = \"xhigh\"\n\n[projects.\"/x\"]\ntrust_level = \"trusted\"\n")
	cx := codex(home)
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	cfg := read()
	if !strings.Contains(cfg, `openai_base_url = "http://127.0.0.1:`) || !strings.Contains(cfg, `/backend-api/codex"`) ||
		!strings.Contains(cfg, `model = "fake/m1"`) || strings.Contains(cfg, "model_provider =") ||
		strings.Contains(cfg, "model_catalog_json") || !strings.Contains(cfg, "[model_providers.magpie]") {
		t.Fatalf("megapie model:\n%s", cfg)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "megapie-models.json")); err == nil {
		t.Error("catalog file written")
	}
	if err := cx.Fields[0].Set("gpt-5.4"); err != nil {
		t.Fatal(err)
	}
	cfg = read()
	if strings.Contains(cfg, "openai_base_url") || !strings.Contains(cfg, `model = "gpt-5.4"`) ||
		!strings.Contains(cfg, `model_reasoning_effort = "xhigh"`) || !strings.Contains(cfg, `trust_level = "trusted"`) {
		t.Fatalf("own model:\n%s", cfg)
	}
}

// A magpie set up as a provider of Codex's, from before, moves to the base
// URL the next time a magpie model is picked, and its table stays: threads
// started on it name it, and without it Codex can't open them (#129).
func TestCodexSignedInLeavesProviderTable(t *testing.T) {
	home, read := codexHome(t, `{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`,
		"model = \"fake/m1\"\nmodel_provider = \"magpie\"\nmodel_catalog_json = \"/x/megapie-models.json\"\n\n[model_providers.magpie]\nname = \"MegaPie\"\nbase_url = \"http://127.0.0.1:3425/v1\"\nwire_api = \"responses\"\n")
	if err := codex(home).Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	cfg := read()
	if !strings.Contains(cfg, "openai_base_url") || strings.Contains(cfg, "model_provider =") || strings.Contains(cfg, "model_catalog_json") ||
		!strings.Contains(cfg, "[model_providers.magpie]") || !strings.Contains(cfg, `experimental_bearer_token = "megapie"`) {
		t.Fatalf("\n%s", cfg)
	}
}

// A provider table the user wrote with spaces around the dots — valid TOML —
// is the same table to magpie: it is reused in place, and left for the
// threads started on it when Codex steps back to its own models, as if
// magpie had written it.
func TestCodexSpacedProviderTable(t *testing.T) {
	home, read := codexHome(t, "", "model = \"gpt-5.5\"\n\n[ model_providers . magpie ]\nname = \"MegaPie\"\nbase_url = \"http://127.0.0.1:1/v1\"\n\n[[skills.config]]\npath = \"/skill\"\n")
	cx := codex(home)
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	cfg := read()
	if strings.Count(cfg, "model_providers") != 1 || !strings.Contains(cfg, `model_provider = "magpie"`) {
		t.Fatalf("provider table was not reused:\n%s", cfg)
	}
	if err := cx.Fields[0].Set(""); err != nil {
		t.Fatal(err)
	}
	if cfg = read(); !cx.Wired() || strings.Contains(cfg, "model =") || !strings.Contains(cfg, "[[skills.config]]") {
		t.Fatalf("client default:\n%s", cfg)
	}
	if err := cx.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if cfg = read(); strings.Count(cfg, "model_providers") != 1 || strings.Contains(cfg, "model_provider =") ||
		!strings.Contains(cfg, `model = "gpt-5.5"`) || !strings.Contains(cfg, "[[skills.config]]") || !strings.Contains(cfg, "127.0.0.1:1/v1") {
		t.Fatalf("disconnect:\n%s", cfg)
	}
}

// Not signed in, Codex's OpenAI provider can't run, so magpie is a provider
// of its own; the base URL is magpie's too, for the threads started on the
// built-in provider (#259).
func TestCodexSignedOutUsesProvider(t *testing.T) {
	home, read := codexHome(t, "", "")
	cx := codex(home)
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	cfg := read()
	if !strings.Contains(cfg, `openai_base_url = "`+codexGatewayURL()+`"`) || !strings.Contains(cfg, `model_provider = "magpie"`) ||
		!strings.Contains(cfg, "[model_providers.magpie]") || !strings.Contains(cfg, "model_catalog_json") {
		t.Fatalf("\n%s", cfg)
	}
	if err := cx.Fields[0].Set(""); err != nil {
		t.Fatal(err)
	}
	if cfg = read(); !cx.Wired() || strings.Contains(cfg, "model =") || !strings.Contains(cfg, "model_catalog_json") || !strings.Contains(cfg, "[model_providers.magpie]") {
		t.Fatalf("client default:\n%s", cfg)
	}
	if err := cx.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if cfg = read(); strings.Contains(cfg, "model =") || strings.Contains(cfg, "openai_base_url") || strings.Contains(cfg, "model_provider =") ||
		strings.Contains(cfg, "model_catalog_json") || strings.Contains(cfg, "[model_providers.magpie]") {
		t.Fatalf("disconnect:\n%s", cfg)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "megapie-models.json")); err == nil {
		t.Error("catalog file left")
	}
}

// A ChatGPT account that has used its allowance up keeps the Codex app from
// sending, so magpie is a provider of Codex's then, with the sign-in
// ChatGPT, magpie at the limit.
func TestCodexUsedUpUsesProvider(t *testing.T) {
	home, read := codexHome(t, `{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`, "")
	codexUsedUp = func() bool { return true }
	codexTakesOver(t, codex(home))
	if err := codex(home).Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	cfg := read()
	if !strings.Contains(cfg, "openai_base_url") || !strings.Contains(cfg, `model_provider = "magpie"`) ||
		!strings.Contains(cfg, "[model_providers.magpie]") || !strings.Contains(cfg, `model = "fake/m1"`) {
		t.Fatalf("\n%s", cfg)
	}
}

func TestCodexLeavesNativeSubagentModelAlone(t *testing.T) {
	const agents = `[agents]
default_subagent_model = "fake/m1"
default_subagent_reasoning_effort = "xhigh"
max_threads = 6`
	home, read := codexHome(t, "", "model = \"gpt-5.5\"\n\n"+agents+"\n")
	cx := codex(home)
	for _, key := range []string{"subagent", "subagent_model", "subagent_effort"} {
		if cx.Field(key) != nil {
			t.Errorf("Codex exposes %s", key)
		}
	}
	if err := cx.Apply("model", "fake/m1"); err != nil {
		t.Fatal(err)
	}
	if cfg := read(); !strings.Contains(cfg, agents) {
		t.Errorf("connecting changed Codex's agents:\n%s", cfg)
	}
	if err := cx.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if cfg := read(); !strings.Contains(cfg, agents) {
		t.Errorf("disconnecting changed Codex's agents:\n%s", cfg)
	}
}

func TestCodexMalformedConfigStopsModelChanges(t *testing.T) {
	const input = "model = \"fake/m1\"\nmodel_provider = \"magpie\"\n\n[agents]\ndefault_subagent_model = [\n"
	for _, model := range []string{"", "gpt-native"} {
		t.Run("model="+model, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, ".codex", "config.toml")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
				t.Fatal(err)
			}
			err := codex(home).Field("model").Set(model)
			if err == nil || !strings.HasPrefix(err.Error(), path+": ") {
				t.Fatalf("expected the config path in the error, got %v", err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != input {
				t.Fatalf("changed config after a parse error:\n%s", got)
			}
		})
	}
}

func TestCodexCheckReportsTOMLParseErrors(t *testing.T) {
	for _, profile := range []string{"", "profile = \"work\"\n"} {
		input := "model = \"fake/m1\"\nmodel_provider = \"magpie\"\n" + profile + "\n[model_providers.magpie]\ninvalid = [\n"
		home, read := codexHome(t, "", input)
		path := filepath.Join(home, ".codex", "config.toml")
		message := codex(home).Check()
		if !strings.HasPrefix(message, path+": line ") || !strings.Contains(message, "column") || !strings.Contains(message, "array is incomplete") {
			t.Fatalf("check did not report the parse location: %q", message)
		}
		if read() != input {
			t.Fatal("check changed the config")
		}
	}
}

// The sign-in field's api puts magpie in as Codex's provider while Codex is
// signed in to ChatGPT, so the Codex app is in its API state; back to
// ChatGPT, Codex keeps its sign-in and magpie's table stays for the threads
// started meanwhile. The choice outlasts a pick of Codex's own models.
func TestCodexLoginAPI(t *testing.T) {
	home, read := codexHome(t, `{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`, "model = \"gpt-5.5\"\n")
	cx := codex(home)
	login := cx.Field("login")
	if login == nil {
		t.Fatal("no login field")
	}
	if err := login.Set("oauth"); err == nil {
		t.Error("an unknown sign-in was taken")
	}
	if err := login.Set("api"); err != nil {
		t.Fatal(err)
	}
	if cfg := read(); cfg != "model = \"gpt-5.5\"\n" {
		t.Fatalf("api on Codex's own model changed the config:\n%s", cfg)
	}
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	cfg := read()
	if !strings.Contains(cfg, "openai_base_url") || !strings.Contains(cfg, `model_provider = "magpie"`) ||
		!strings.Contains(cfg, "[model_providers.magpie]") || !strings.Contains(cfg, "model_catalog_json") {
		t.Fatalf("api:\n%s", cfg)
	}
	if err := login.Set(""); err != nil {
		t.Fatal(err)
	}
	cfg = read()
	if !strings.Contains(cfg, "openai_base_url") || strings.Contains(cfg, "model_provider =") ||
		strings.Contains(cfg, "model_catalog_json") || !strings.Contains(cfg, "[model_providers.magpie]") ||
		!strings.Contains(cfg, `model = "fake/m1"`) {
		t.Fatalf("back to ChatGPT:\n%s", cfg)
	}
	if err := login.Set("api"); err != nil {
		t.Fatal(err)
	}
	if cfg = read(); !strings.Contains(cfg, `model_provider = "magpie"`) || strings.Count(cfg, "openai_base_url") != 1 {
		t.Fatalf("api again:\n%s", cfg)
	}
	if err := cx.Fields[0].Set(""); err != nil {
		t.Fatal(err)
	}
	if got := login.Get(); got != "api" {
		t.Fatalf("login after default = %q", got)
	}
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	if cfg = read(); !strings.Contains(cfg, `model_provider = "magpie"`) {
		t.Fatalf("api after default:\n%s", cfg)
	}
}

func TestCodexSyncPutsProviderTableBack(t *testing.T) {
	home, read := codexHome(t, chatGPTAuth, "")
	cx := codex(home)
	if err := cx.Connect(); err != nil {
		t.Fatal(err)
	}
	if err := edit.DelTOMLTable(cx.Path, "model_providers.magpie"); err != nil {
		t.Fatal(err)
	}
	if err := codex(home).Sync(); err != nil {
		t.Fatal(err)
	}
	cfg := read()
	if !strings.Contains(cfg, "[model_providers.magpie]") || !strings.Contains(cfg, `wire_api = "responses"`) ||
		strings.Contains(cfg, "model_provider =") {
		t.Fatalf("\n%s", cfg)
	}
	// Codex on its own model, not through magpie: nothing is added
	home, read = codexHome(t, `{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`, "model = \"gpt-5.5\"\n")
	if err := codex(home).Sync(); err != nil {
		t.Fatal(err)
	}
	if cfg := read(); cfg != "model = \"gpt-5.5\"\n" {
		t.Fatalf("own model:\n%s", cfg)
	}
}

// #2545: a key made under Gateway keys, put in the provider table's
// experimental_bearer_token in place of magpie's, goes through magpie all
// the same, so a model pick keeps it, as a sync keeps one. A key the
// gateway doesn't take is still wired over.
func TestCodexPickKeepsAGatewayKeyOfTheUsers(t *testing.T) {
	home, read := codexHome(t, `{"tokens":{"access_token":"x","id_token":"x.e30.x"}}`,
		"model = \"gpt-5.5\"\n\n[projects.\"/x\"]\ntrust_level = \"trusted\"\n")
	cx := codex(home)
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	if cfg := read(); !strings.Contains(cfg, `experimental_bearer_token = "megapie"`) {
		t.Fatalf("not wired:\n%s", cfg)
	}
	secret, err := access.Update("add-key", access.Change{Name: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".codex", "config.toml")
	if err := edit.SetTOMLKey(path, "model_providers.magpie", "experimental_bearer_token", secret); err != nil {
		t.Fatal(err)
	}
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	if cfg := read(); !strings.Contains(cfg, `experimental_bearer_token = "`+secret+`"`) {
		t.Fatalf("a model pick wrote over the user's caller key:\n%s", cfg)
	}
	if err := edit.SetTOMLKey(path, "model_providers.magpie", "experimental_bearer_token", "sk-not-this-gateways"); err != nil {
		t.Fatal(err)
	}
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	if cfg := read(); strings.Contains(cfg, `experimental_bearer_token = "sk-not-this-gateways"`) {
		t.Fatalf("a key the gateway doesn't take is kept:\n%s", cfg)
	}
}

// route points Codex at one of magpie's models, as picking one does, and
// fails the test if the config isn't routed afterwards.
func route(t *testing.T, cx *Agent, read func() string) {
	t.Helper()
	if err := cx.Fields[0].Set("fake/m1"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(), "openai_base_url") {
		t.Fatalf("not routed:\n%s", read())
	}
}

// quietCodex says whether a Codex runs and what its app-server answers, for
// the test's length.
func quietCodex(t *testing.T, running bool, daemon provider.CodexDaemonCheck) {
	t.Helper()
	wasRunning, wasKeep := codexRunning, keepCodexDaemon
	t.Cleanup(func() { codexRunning, keepCodexDaemon = wasRunning, wasKeep })
	codexRunning = func() bool { return running }
	keepCodexDaemon = func(context.Context, string, time.Time) provider.CodexDaemonCheck { return daemon }
}
