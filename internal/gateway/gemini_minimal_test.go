package gateway

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// Gemini's MINIMAL asks a model on another API for no more thinking than
// LOW does, and in one request: a level it isn't known to have is none to
// send it. One known to have the level is asked at it.
func TestGeminiMinimalIsNoMoreThanLow(t *testing.T) {
	asked := func(t *testing.T, proto provider.Protocol, model, level string, known ...string) string {
		t.Helper()
		f := &fake{reply: okIn[proto], refuse: func(body []byte) (int, string) {
			if len(known) == 0 && strings.Contains(string(body), `"minimal"`) {
				return 400, `{"type":"error","error":{"type":"invalid_request_error","message":"effort: Input should be 'low', 'medium', 'high', 'xhigh' or 'max'"}}`
			}
			return 0, ""
		}}
		speaking(t, proto, f)
		p, err := provider.Find("fake")
		if err != nil {
			t.Fatal(err)
		}
		p.Models = []string{model}
		if err := provider.Save(*p); err != nil {
			t.Fatal(err)
		}
		if len(known) > 0 {
			if err := provider.SetModelEfforts("fake/"+model, known); err != nil {
				t.Fatal(err)
			}
		}
		code, said := post(t, "/v1beta/models/fake/"+model+":streamGenerateContent?alt=sse",
			`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":32000,"thinkingConfig":{"thinkingLevel":"`+level+`"}}}`)
		if code != 200 || !strings.Contains(said, "ok") || f.calls != 1 {
			t.Errorf("%s at %s: %d after %d requests: %.300s", model, level, code, f.calls, said)
		}
		return string(f.got)
	}
	for _, c := range []struct {
		proto       provider.Protocol
		model, said string
		known       []string
	}{
		{provider.Anthropic, "claude-opus-5-5", "output_config.effort", nil},
		{provider.Anthropic, "claude-sonnet-4-5", "thinking.budget_tokens", nil},
		{provider.Anthropic, "claude-sonnet-4-5", "thinking.budget_tokens", []string{"minimal", "low", "medium", "high"}},
		{provider.Chat, "m1", "reasoning_effort", nil},
		{provider.Responses, "m1", "reasoning.effort", nil},
	} {
		low, minimal := gjson.Get(asked(t, c.proto, c.model, "LOW", c.known...), c.said).String(), gjson.Get(asked(t, c.proto, c.model, "MINIMAL", c.known...), c.said).String()
		if low == "" || minimal != low {
			t.Errorf("%s on %s, levels %v: %s is %q at MINIMAL, %q at LOW", c.model, c.proto, c.known, c.said, minimal, low)
		}
	}
	if got := gjson.Get(asked(t, provider.Chat, "m1", "MINIMAL", "minimal", "low", "medium", "high"), "reasoning_effort").String(); got != "minimal" {
		t.Errorf("a model with the level is asked at %q", got)
	}
}
