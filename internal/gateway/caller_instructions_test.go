package gateway

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func TestLegacyConciseSettingLeavesTheRequestAlone(t *testing.T) {
	fresh(t)
	if err := os.MkdirAll(settings.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.Path(), []byte(`{"conciseOutput":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	up := &bodies{}
	vendor := httptest.NewServer(up.vendor(provider.Chat))
	t.Cleanup(vendor.Close)
	if err := provider.Save(provider.Provider{
		ID: "fake", Name: "Fake", Key: "k", Models: []string{"sol"},
		Chat: vendor.URL + "/v1",
	}); err != nil {
		t.Fatal(err)
	}
	body := `{"model":"fake/sol","max_tokens":42,"temperature":0.3,"reasoning":{"effort":"high"},"messages":[{"role":"system","content":"AGENT"},{"role":"user","content":"hi"}]}`
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	got := up.last()
	for path, want := range map[string]string{
		"model":            "sol",
		"max_tokens":       "42",
		"temperature":      "0.3",
		"reasoning.effort": "high",
	} {
		if value := gjson.Get(got, path).String(); value != want {
			t.Errorf("%s on the wire is %q, want %q\n%s", path, value, want, got)
		}
	}
	if system := chatSystem(got); system != "AGENT" {
		t.Fatalf("agent instructions changed: %s", got)
	}
}

func TestModelPromptKeepsCallerVerbosity(t *testing.T) {
	fresh(t)
	if err := settings.Save(settings.Settings{
		ModelSystemPrompts: map[string]string{"fake/sol": "MODEL"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name       string
		from       provider.Protocol
		body       string
		verbosity  string
		want       string
		format     string
		systemText func(string) string
	}{
		{"responses-low", provider.Responses,
			`{"model":"sol","input":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"AGENT"}]}],"text":{"verbosity":"low","format":{"type":"text"}}}`,
			"text.verbosity", "low", "text",
			func(body string) string { return gjson.Get(body, "input.1.content.0.text").String() }},
		{"responses-high", provider.Responses,
			`{"model":"sol","input":[{"type":"message","role":"developer","content":[{"type":"input_text","text":"AGENT"}]}],"text":{"verbosity":"high"}}`,
			"text.verbosity", "high", "",
			func(body string) string { return gjson.Get(body, "input.1.content.0.text").String() }},
		{"chat-low", provider.Chat,
			`{"model":"sol","verbosity":"low","messages":[{"role":"system","content":"AGENT"},{"role":"user","content":"hi"}]}`,
			"verbosity", "low", "",
			chatSystem},
		{"chat-high", provider.Chat,
			`{"model":"sol","verbosity":"high","messages":[{"role":"system","content":"AGENT"},{"role":"user","content":"hi"}]}`,
			"verbosity", "high", "",
			chatSystem},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/", nil)
			p := provider.Provider{ID: "fake", Models: []string{"sol"}}
			got := string(withModelSystem(agentTurn(r), p, "sol", c.from, []byte(c.body)))
			system := c.systemText(got)
			if strings.Contains(system, "When you give the final answer, be concise") {
				t.Fatalf("the concise rule was added beside the caller's verbosity\n%s", got)
			}
			if !strings.Contains(got, "AGENT") || !strings.Contains(system, "MODEL") {
				t.Fatalf("the agent or model's own prompt was changed: %q\n%s", system, got)
			}
			if value := gjson.Get(got, c.verbosity).String(); value != c.want {
				t.Fatalf("%s is %q, want %q\n%s", c.verbosity, value, c.want, got)
			}
			if c.format != "" {
				if value := gjson.Get(got, "text.format.type").String(); value != c.format {
					t.Fatalf("text.format is %q, want %q\n%s", value, c.format, got)
				}
			}
		})
	}
}
