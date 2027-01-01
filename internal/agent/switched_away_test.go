package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/tidwall/jsonc"
	"gopkg.in/yaml.v3"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/gateway"
)

// switchedAway is an agent whose list of MegaPie's models waits in its files
// (ListOnly) while it runs a model of its own: the user's files, named from
// the folder of the agent's config, and what is written in them later, with
// MegaPie connected, by the agent's own model picker and by the user.
type switchedAway struct {
	id      string
	version string // of the agent's command, where a file's shape goes by it
	files   map[string]string
	picked  map[string][]edit.KV // nil: the user deleted the file
}

func switchedAwayCases() []switchedAway {
	// where Crush keeps the models picked in it
	crushData := "../../.local/share/crush/crush.json"
	if runtime.GOOS == "windows" {
		crushData = "crush.json"
	}
	openCode := `{"model": "anthropic/claude-opus-5-5", "provider": {"mine": {"npm": "@ai-sdk/openai-compatible", "options": {"baseURL": "https://mine.example/v1"}}}}`
	openCodePick := []edit.KV{{Path: "model", Value: "mine/big"}, {Path: "provider.mine.models.big.name", Value: "Big"}}
	air := `{"agent_servers": {"Mine": {"command": "/opt/mine", "args": ["acp"]}}}`
	airPick := map[string][]edit.KV{"acp.json": {{Path: "agent_servers.Mine.env.LOG", Value: "1"}}, magpieID + "-opencode.json": nil}
	return []switchedAway{
		{id: nextaiID, files: map[string]string{"config.json": nextaiUser}, picked: map[string][]edit.KV{
			"config.json": {{Path: "provider", Value: "Ollama"}},
		}},
		{id: deeptutorID, files: map[string]string{"model_catalog.json": deeptutorUser, ".locks/model_catalog.json.lock": "\x00"}, picked: map[string][]edit.KV{
			"model_catalog.json": {{Path: "services.llm.active_profile_id", Value: "llm-profile-ds"}, {Path: "services.llm.active_model_id", Value: "llm-model-ds-chat"}},
		}},
		{id: "opencode", files: map[string]string{"opencode.json": openCode}, picked: map[string][]edit.KV{"opencode.json": openCodePick}},
		{id: "opencode", version: "2.4.4", files: map[string]string{
			"opencode.json": `{"model": "anthropic/claude-opus-5-5", "providers": {"mine": {"package": "aisdk:@ai-sdk/openai-compatible", "settings": {"baseURL": "https://mine.example/v1"}}}}`,
		}, picked: map[string][]edit.KV{
			"opencode.json": {{Path: "model", Value: "mine/big"}, {Path: "providers.mine.models.big.name", Value: "Big"}},
		}},
		{id: "mimocode", files: map[string]string{"mimocode.json": openCode}, picked: map[string][]edit.KV{"mimocode.json": openCodePick}},
		{id: "deveco", files: map[string]string{"deveco.json": openCode}, picked: map[string][]edit.KV{"deveco.json": openCodePick}},
		{id: "openchamber", files: map[string]string{
			"preferences.json":          `{"version": 1, "fields": {"defaultModel": {"value": "anthropic/claude-opus-5-5", "updatedAt": 1}}}`,
			"../opencode/opencode.json": openCode,
		}, picked: map[string][]edit.KV{
			"preferences.json":          {{Path: "fields.defaultModel.value", Value: "mine/big"}, {Path: "fields.defaultModel.updatedAt", Value: 2}, {Path: "fields.theme.value", Value: "dark"}},
			"../opencode/opencode.json": {{Path: "provider.mine.options.timeout", Value: 60000}},
		}},
		{id: "goose", files: map[string]string{"config.yaml": "GOOSE_PROVIDER: anthropic\nGOOSE_MODEL: claude-opus-5-5\n"}, picked: map[string][]edit.KV{
			"config.yaml": {{Path: "GOOSE_PROVIDER", Value: "openai"}, {Path: "GOOSE_MODEL", Value: "gpt-5.5"}, {Path: "GOOSE_MODE", Value: "auto"}},
		}},
		{id: "goose", version: "1.53.0", files: map[string]string{"config.yaml": "active_provider: anthropic\nproviders:\n  anthropic:\n    enabled: true\n    model: claude-opus-5-5\n    configured: true\n"}, picked: map[string][]edit.KV{
			"config.yaml": {{Path: "active_provider", Value: "openai"}, {Path: "providers.openai", Value: map[string]any{"enabled": true, "model": "gpt-5.5", "configured": true}}},
		}},
		{id: "crush", files: map[string]string{"crush.json": `{"providers": {"mine": {"type": "openai-compat", "base_url": "https://mine.example/v1"}}}`}, picked: map[string][]edit.KV{
			"crush.json": {{Path: "providers.mine.extra_headers.X-Team", Value: "a"}},
			crushData:    {{Path: "models.large", Value: map[string]any{"provider": "mine", "model": "big", "max_tokens": 64000, "think": true}}},
		}},
		{id: "penguin", files: map[string]string{".project_config.toml": "default_model = { provider = \"openai\", model_id = \"gpt-5.5\" }\n\n[providers.mine]\nbase_url = \"https://mine.example/v1\"\n\n[[models]]\nprovider = \"mine\"\nmodel_id = \"big\"\n"}, picked: map[string][]edit.KV{
			".project_config.toml": {{Path: "default_model", Value: edit.Raw(`{ provider = "mine", model_id = "big" }`)}, {Path: "providers.mine.client_type", Value: "openai-chat"}},
		}},
		{id: "air", files: map[string]string{"acp.json": air}, picked: airPick},
		{id: "air-ide", files: map[string]string{"acp.json": air}, picked: airPick},
		{id: "commandcode", files: map[string]string{
			"settings.json":  `{"model": "anthropic/claude-opus-5-5"}`,
			"providers.json": `{"provider": {"mine": {"api": "openai-completions", "baseURL": "https://mine.example/v1", "models": {"big": {}}}}}`,
		}, picked: map[string][]edit.KV{
			"settings.json":  {{Path: "model", Value: "openai/gpt-5.5"}, {Path: "theme", Value: "dark"}},
			"providers.json": {{Path: "provider.mine.name", Value: "Mine"}},
		}},
		{id: "fx", files: map[string]string{"settings.json": `{"provider": "mine", "models": {"mine": "big"}, "providers": {"mine": {"base_url": "https://mine.example/v1"}}}`}, picked: map[string][]edit.KV{
			"settings.json": {{Path: "provider", Value: "grok"}, {Path: "models.grok", Value: "grok-4.7"}, {Path: "providers.mine.reviewer_model", Value: "small"}},
		}},
		{id: "omp", files: map[string]string{
			"config.yml": "modelRoles:\n  default: anthropic/claude-opus-5-5\nenabledModels:\n  - anthropic/claude-opus-5-5\n",
			"models.yml": "providers:\n  mine:\n    baseUrl: https://mine.example/v1\n",
		}, picked: map[string][]edit.KV{
			"config.yml": {{Path: "modelRoles.default", Value: "mine/big:high"}, {Path: "theme", Value: "dark"}},
			"models.yml": {{Path: "providers.mine.api", Value: "openai-completions"}},
		}},
		{id: "qwen", version: "1.0.0", files: map[string]string{"settings.json": `{"model": {"name": "qwen3-coder"}, "security": {"auth": {"selectedType": "qwen-oauth"}}, "providers": {"mine": {"baseUrl": "https://mine.example/v1", "models": [{"model": "big"}]}}}`}, picked: map[string][]edit.KV{
			"settings.json": {{Path: "model.name", Value: "mine/big"}, {Path: "security.auth.selectedType", Value: "openai"}, {Path: "providers.mine.apiKey", Value: "sk-mine"}},
		}},
		{id: "qwen", version: "0.21.9", files: map[string]string{"settings.json": `{"model": {"name": "qwen3-coder"}, "security": {"auth": {"selectedType": "qwen-oauth"}}, "modelProviders": {"openai": [{"id": "big", "baseUrl": "https://mine.example/v1", "envKey": "MINE_KEY"}]}, "env": {"MINE_KEY": "sk-mine"}}`}, picked: map[string][]edit.KV{
			"settings.json": {{Path: "model.name", Value: "big"}, {Path: "security.auth.selectedType", Value: "openai"}, {Path: "env.MINE_ORG", Value: "a"}},
		}},
		{id: "oi", files: map[string]string{"config.json": `{"model": "anthropic/claude-opus-5-5", "providers": {"mine": {"api": "openai-completions", "base_url": "https://mine.example/v1"}}}`}, picked: map[string][]edit.KV{
			"config.json": {{Path: "model", Value: "mine/big"}, {Path: "providers.mine.models.big.name", Value: "Big"}},
		}},
		{id: "openclaw", files: map[string]string{"openclaw.json": `{"models": {"providers": {"mine": {"baseUrl": "https://mine.example/v1", "models": []}}}, "agents": {"defaults": {"model": {"primary": "anthropic/claude-opus-5-5", "fallbacks": ["openai/gpt-5.5"]}, "models": {"anthropic/claude-opus-5-5": {}}, "modelPolicy": {"allow": ["anthropic/*"]}}}}`}, picked: map[string][]edit.KV{
			"openclaw.json": {{Path: "agents.defaults.model.primary", Value: "mine/big"}, {Path: "agents.defaults.models.mine/big", Value: map[string]any{}}, {Path: "models.providers.mine.timeoutSeconds", Value: 60}},
		}},
		{id: "jcode", files: map[string]string{"config.toml": "[provider]\ndefault_provider = \"claude\"\ndefault_model = \"claude-opus-5-5\"\n\n[providers.mine]\ntype = \"openai-compatible\"\nbase_url = \"https://mine.example/v1\"\n"}, picked: map[string][]edit.KV{
			"config.toml": {{Path: "provider.default_provider", Value: "mine"}, {Path: "provider.default_model", Value: "big"}, {Path: "providers.mine.api_key_env", Value: "MINE_KEY"}},
		}},
		{id: "vibe", files: map[string]string{"config.toml": "active_model = \"devstral-2\"\n\n[[providers]]\nname = \"mine\"\napi_base = \"https://mine.example/v1\"\n\n[[models]]\nname = \"big\"\nprovider = \"mine\"\nalias = \"big\"\n"}, picked: map[string][]edit.KV{
			"config.toml": {{Path: "active_model", Value: "big"}, {Path: "theme", Value: "dark"}},
		}},
		{id: "droid", files: map[string]string{"settings.json": `{"sessionDefaultSettings": {"model": "claude-opus-5-5"}, "customModels": [{"model": "big", "id": "custom:big", "baseUrl": "https://mine.example/v1", "apiKey": "k", "provider": "openai"}]}`}, picked: map[string][]edit.KV{
			"settings.json": {{Path: "sessionDefaultSettings.model", Value: "custom:big"}, {Path: "sessionDefaultSettings.reasoningEffort", Value: "high"}},
		}},
		{id: "kun", files: map[string]string{kunRegistry: `{"schemaVersion": 2, "revision": 1, "profiles": {"mine": {"id": "mine", "name": "Mine", "kind": "http", "baseUrl": "https://mine.example/v1", "models": ["big", "small"], "selectedModel": "small"}}, "defaultProviderId": "mine", "defaultAccountId": "default", "defaultModel": "small"}`}, picked: map[string][]edit.KV{
			kunRegistry: {{Path: "defaultProviderId", Value: "mine"}, {Path: "defaultModel", Value: "big"}, {Path: "profiles.mine.selectedModel", Value: "big"}},
		}},
		{id: "atomcode", files: map[string]string{"config.toml": "default_provider = \"mine\"\ndefault_model = \"mine\"\n\n[providers.mine]\nmodel = \"small\"\nbase_url = \"https://mine.example/v1\"\n\n[models.big]\nmodel = \"big\"\n"}, picked: map[string][]edit.KV{
			"config.toml": {{Path: "default_model", Value: "big"}, {Path: "models.big.max_tokens", Value: 64000}},
		}},
		{id: "cc-haha", files: map[string]string{
			"providers.json": stringified(`{"schemaVersion": 11, "activeId": "glm", "providers": [{"id": "glm", "presetId": "zhipuglm", "models": {"main": "glm-5"}}, {"id": "mine", "presetId": "custom", "models": {"main": "big"}}], "providerOrder": ["glm", "mine", "claude-official"]}`),
			"settings.json":  stringified(`{"providerEnvOwner": "glm", "env": {"ANTHROPIC_BASE_URL": "https://glm.example"}}`),
		}, picked: map[string][]edit.KV{
			"providers.json": {{Path: "activeId", Value: "mine"}},
			"settings.json":  {{Path: "providerEnvOwner", Value: "mine"}, {Path: "env.ANTHROPIC_BASE_URL", Value: "https://mine.example"}},
		}},
		// an entry of cc-haha's Magpie preset the user made, which Connect uses
		{id: "cc-haha", version: "with a Magpie entry", files: map[string]string{
			"providers.json": stringified(`{"schemaVersion": 11, "activeId": "work", "providers": [{"id": "work", "presetId": "magpie", "baseUrl": "http://192.168.1.5:3425", "models": {"main": "glm/glm-5"}}, {"id": "mine", "presetId": "custom", "models": {"main": "big"}}], "providerOrder": ["work", "mine", "claude-official"]}`),
		}, picked: map[string][]edit.KV{
			"providers.json": {{Path: "activeId", Value: "mine"}},
		}},
	}
}

// stringified is a file cc-haha writes: JSON.stringify(…, null, 2).
func stringified(s string) string {
	var b bytes.Buffer
	json.Indent(&b, []byte(s), "", "  ")
	return b.String()
}

func (c switchedAway) name() string { return strings.TrimSpace(c.id + " " + c.version) }

// home puts the agent, with the user's files, in a home of its own.
func (c switchedAway) home(t *testing.T) (home string, a *Agent) {
	t.Helper()
	qwenWas, openCodeWas := qwenCLIVersion, openCodeVersion
	t.Cleanup(func() { qwenCLIVersion, openCodeVersion = qwenWas, openCodeWas })
	qwenCLIVersion = func(string) string { return c.version }
	openCodeVersion = func() string { return c.version }
	home, _ = codexHome(t, "", "")
	c.write(t)
	return home, mustFind(t, c.id)
}

func (c switchedAway) write(t *testing.T) {
	t.Helper()
	for name, body := range c.files {
		writeFile(t, filepath.Join(filepath.Dir(mustFind(t, c.id).Path), name), body)
	}
}

func (c switchedAway) pick(t *testing.T, a *Agent) {
	t.Helper()
	for name, kvs := range c.picked {
		path := filepath.Join(filepath.Dir(a.Path), name)
		if kvs == nil {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			continue
		}
		os.MkdirAll(filepath.Dir(path), 0o755)
		for _, kv := range kvs {
			var err error
			table, key := "", kv.Path
			if i := strings.LastIndexByte(kv.Path, '.'); i >= 0 {
				table, key = kv.Path[:i], kv.Path[i+1:]
			}
			switch {
			case strings.HasSuffix(path, ".json"):
				err = edit.SetJSON(path, kv)
			case !strings.HasSuffix(path, ".toml"):
				err = edit.SetYAML(path, kv)
			case table != "":
				err = edit.SetTOMLKey(path, table, key, kv.Value)
			default:
				err = edit.SetTOMLTop(path, kv)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

// homeFiles is each file under home, MegaPie's own folders aside.
func homeFiles(t *testing.T, home string) map[string]string {
	t.Helper()
	out := filesUnder(t, home)
	maps.DeleteFunc(out, func(p, _ string) bool {
		return strings.HasPrefix(p, appdir.Config()+string(filepath.Separator)) || strings.HasPrefix(p, appdir.Cache()+string(filepath.Separator))
	})
	return out
}

// homeSays is what those files say, by their names under home.
func homeSays(t *testing.T, home string) map[string]any {
	t.Helper()
	out := map[string]any{}
	for p, b := range homeFiles(t, home) {
		rel, _ := filepath.Rel(home, p)
		rel = filepath.ToSlash(rel)
		var err error
		m := map[string]any{}
		switch filepath.Ext(p) {
		case ".json":
			err = json.Unmarshal(jsonc.ToJSON([]byte(b)), &m)
		case ".toml":
			err = toml.Unmarshal([]byte(b), &m)
		case ".yaml", ".yml":
			err = yaml.Unmarshal([]byte(b), &m)
		default:
			out[rel] = b
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v\n%s", p, err, b)
		}
		delete(m, "revision") // Kun counts its changes there
		out[rel] = m
	}
	return out
}

// A model of the user's own picked in the agent leaves MegaPie's list
// waiting in its files, and a Disconnect or an uninstall then said it was
// done with the provider still there, naming a gateway that uninstalling
// takes away. Disconnected, the agent's files say what they would had
// MegaPie never been connected: the model the user picked, all they wrote
// beside MegaPie's, and nothing of MegaPie's.
func TestDisconnectAfterAnOwnModelWasPickedInTheAgent(t *testing.T) {
	covered := map[string]bool{}
	for _, c := range switchedAwayCases() {
		covered[c.id] = true
		t.Run(c.name(), func(t *testing.T) {
			home, a := c.home(t)
			c.pick(t, a)
			want, wantOn := homeSays(t, home), a.Values()

			home, a = c.home(t)
			if err := a.Connect(); err != nil {
				t.Fatal(err)
			}
			if !a.Wired() {
				t.Fatalf("not on MegaPie after Connect: %v", a.Values())
			}
			c.pick(t, a)
			if a.Wired() || !a.Connected() {
				t.Fatalf("its own model picked in it: on MegaPie %v, connected %v; %v", a.Wired(), a.Connected(), a.Values())
			}
			if err := a.Disconnect(); err != nil {
				t.Fatal(err)
			}
			if a.Connected() {
				t.Error("still connected")
			}
			if on := a.Values(); !reflect.DeepEqual(on, wantOn) {
				t.Errorf("it is on %v, want %v", on, wantOn)
			}
			got := homeSays(t, home)
			for p := range got {
				if b := readFile(filepath.Join(home, p)); strings.Contains(b, gateway.Addr()) || strings.Contains(b, magpieID) {
					t.Errorf("%s still names MegaPie:\n%s", p, b)
				}
				if want[p] == nil {
					t.Errorf("%s left behind", p)
				}
			}
			for p, w := range want {
				if !reflect.DeepEqual(got[p], w) {
					t.Errorf("%s says\n%v\nwant\n%v", p, got[p], w)
				}
			}
		})
	}
	codexHome(t, "", "")
	for _, a := range All() {
		if a.ListOnly && a.Joined == nil && a.Field("model") != nil && !covered[a.ID] {
			t.Errorf("%s keeps MegaPie's list while it runs a model of its own, and has no case here", a.ID)
		}
	}
}

func TestDisconnectKeepsRestoredOpenCodeProvider(t *testing.T) {
	for _, c := range switchedAwayCases() {
		if c.id != "opencode" && c.id != "mimocode" && c.id != "deveco" && c.id != "openchamber" {
			continue
		}
		t.Run(c.name(), func(t *testing.T) {
			_, a := c.home(t)
			if err := a.Connect(); err != nil {
				t.Fatal(err)
			}
			c.write(t)
			c.pick(t, a)
			path := a.Path
			if c.id == "openchamber" {
				path = mustFind(t, "opencode").Path
			}
			if err := edit.SetJSON(path,
				edit.KV{Path: openCodeV1Key + ".options", Value: map[string]string{"baseURL": gatewayV1(), "apiKey": "my-key"}},
				edit.KV{Path: openCodeNativeKey + ".settings", Value: map[string]string{"baseURL": "https://mine.example/v1", "apiKey": gateway.Token}},
			); err != nil {
				t.Fatal(err)
			}
			want := readFile(path)
			if err := a.Disconnect(); err != nil {
				t.Fatal(err)
			}
			if a.Connected() {
				t.Error("still connected after disconnect")
			}
			if readFile(path) != want {
				t.Error("disconnect changed the user's restored OpenCode config")
			}
		})
	}
}

// Disconnect takes MegaPie's list out, and nothing else: a provider named
// megapie in an agent MegaPie never connected is the user's, and files the
// user has put back by hand since have nothing of MegaPie's in them.
func TestDisconnectWritesNoFileWithoutMegaPiesList(t *testing.T) {
	for _, c := range switchedAwayCases() {
		for _, own := range []struct {
			name string
			make func(t *testing.T, home string, a *Agent)
		}{
			{"provider named by hand", func(t *testing.T, home string, a *Agent) {
				c.pick(t, a)
				forget(a.ID + ".connect.was")
				a.forgetSetUp()
				if a.Connected() {
					t.Fatal("MegaPie takes it for connected")
				}
			}},
			{"files put back by hand", func(t *testing.T, home string, a *Agent) {
				for p := range homeFiles(t, home) {
					os.Remove(p)
				}
				c.write(t)
				c.pick(t, a)
				if a.Wired() || !a.Connected() {
					t.Fatalf("on MegaPie %v, connected %v", a.Wired(), a.Connected())
				}
			}},
		} {
			t.Run(c.name()+"/"+own.name, func(t *testing.T) {
				home, a := c.home(t)
				if err := a.Connect(); err != nil {
					t.Fatal(err)
				}
				own.make(t, home, a)
				was := homeFiles(t, home)
				if err := a.Disconnect(); err != nil {
					t.Fatal(err)
				}
				if a.Connected() {
					t.Error("still connected")
				}
				now := homeFiles(t, home)
				for p, b := range was {
					if now[p] != b {
						t.Errorf("%s written:\n%s\nwas\n%s", p, now[p], b)
					}
				}
				for p := range now {
					if _, ok := was[p]; !ok {
						t.Errorf("%s made", p)
					}
				}
			})
		}
	}
}

// Kun's connections change only through a running Kun: closed, it keeps
// MegaPie's, and Disconnect says so rather than that it is done.
func TestDisconnectOfAClosedKunIsNotDone(t *testing.T) {
	i := slices.IndexFunc(switchedAwayCases(), func(c switchedAway) bool { return c.id == "kun" })
	c := switchedAwayCases()[i]
	_, a := c.home(t)
	if err := a.Connect(); err != nil {
		t.Fatal(err)
	}
	c.pick(t, a)
	open := kunLive
	t.Cleanup(func() { kunLive = open })
	kunLive = func(string) *kunClient { return nil }
	if err := a.Disconnect(); !errors.Is(err, errKunDown) || !a.Connected() {
		t.Fatalf("Kun closed: %v, connected %v", err, a.Connected())
	}
	kunLive = open
	if err := a.Disconnect(); err != nil || a.Connected() || strings.Contains(readFile(a.Path), gateway.Addr()) {
		t.Fatalf("Kun open again: %v, connected %v\n%s", err, a.Connected(), readFile(a.Path))
	}
}
