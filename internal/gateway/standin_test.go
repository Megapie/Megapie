package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

func TestStandIn(t *testing.T) {
	setHome(t, t.TempDir())
	f := &fake{t: t, ctype: "application/json", reply: `{"id":"c1","choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`}
	setup(t, provider.Chat, f)
	var asked []string
	gw := New()
	gw.Agents.StandIn = func(agent, model string) string { asked = append(asked, model); return "fake/m1" }

	code, body := postJSON(t, gw, "/v1/chat/completions", `{"model":"claude-haiku-4-5-20251001","messages":[{"role":"user","content":"hi"}]}`)
	if code != 404 || len(asked) != 0 || f.calls != 0 {
		t.Fatalf("unknown model: %d %s, stand-ins %v, upstream calls %d", code, body, asked, f.calls)
	}
	for _, m := range []string{"m1", "fake/m1", "fake/other"} {
		asked = nil
		if code, body := postJSON(t, gw, "/v1/chat/completions", `{"model":"`+m+`","messages":[{"role":"user","content":"hi"}]}`); code != 200 || len(asked) != 0 {
			t.Fatalf("%s: %d %s, stand-in asked for %v", m, code, body, asked)
		}
	}
}

func TestCodexAutoReviewUsesOnlyItsRequestedModel(t *testing.T) {
	setHome(t, t.TempDir())
	f := &fake{t: t}
	setup(t, provider.Chat, f)
	p, _ := provider.Find("fake")
	p.Models = []string{"m1", "m2"}
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{ID: "my-group", Name: "Mine", Members: []string{"fake/m2"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	ask := func(s *Server, model string, review bool) *httptest.ResponseRecorder {
		f.got = nil
		f.reply = sse(
			`data: {"id":"c1","choices":[{"index":0,"delta":{"content":"ok"}}]}`,
			`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`,
			`data: [DONE]`)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"`+model+`","input":"review this","stream":true}`))
		req.Header.Set("User-Agent", "codex_cli_rs/0.162.0 (Mac OS 26.2.0; arm64) Apple_Terminal/455")
		// Codex, known here by its token, as the agents package isn't
		// there to name its User-Agent
		req.Header.Set("Authorization", "Bearer "+TokenFor("codex"))
		if review {
			req.Header.Set("x-openai-subagent", "guardian")
		}
		s.Handler().ServeHTTP(rec, req)
		return rec
	}

	s := New()
	if rec := ask(s, "codex-auto-review", true); rec.Code != 404 {
		t.Fatalf("a review before any turn: %d %s", rec.Code, rec.Body.String())
	}
	if rec := ask(s, "fake/m1", false); rec.Code != 200 {
		t.Fatalf("a turn: %d %s", rec.Code, rec.Body.String())
	}
	if rec := ask(s, "codex-auto-review", true); rec.Code != 404 || len(f.got) != 0 {
		t.Fatalf("the review after a turn: %d %s, upstream %s", rec.Code, rec.Body.String(), f.got)
	}
	// another unknown name, not a review, is still turned away
	if rec := ask(s, "gpt-nope", false); rec.Code != 404 {
		t.Fatalf("an unknown turn model: %d", rec.Code)
	}

	for _, name := range []string{"my-group", "Mine"} {
		if rec := ask(s, name, false); rec.Code != 200 || modelOf(f.got) != "m2" {
			t.Fatalf("%s: a turn %d %s", name, rec.Code, rec.Body.String())
		}
	}
}

// Claude Code (here as T3 Code runs it) names each of Anthropic's models by
// its full id; every id of a family goes to the model Claude Code's tier for
// that family is set to, whether or not a provider of the user's serves the
// id itself (KevinXC on Discord: claude-sonnet-4-6 went to the sonnet tier,
// claude-sonnet-5 and claude-fable-5-1 to the Claude account, spent, 429).
func TestClaudeTierStandInByFamily(t *testing.T) {
	setHome(t, t.TempDir())
	f := &fake{t: t, ctype: "application/json", reply: `{"id":"msg","type":"message","role":"assistant","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`}
	up := setup(t, provider.Anthropic, f)
	p, _ := provider.Find("fake")
	p.Models = []string{"main", "flash", "sol", "astra", "grok"}
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	// the user's Claude account, as magpie serves it, by Anthropic's ids
	native := []string{"claude-sonnet-5", "claude-sonnet-5-5", "claude-fable-5-1", "claude-fable-5", "claude-opus-5", "claude-opus-5-5", "claude-sonnet-4-6"}
	if err := provider.Save(provider.Provider{ID: "anth", Name: "Anth", Key: "k", Anthropic: up.URL, Models: native}); err != nil {
		t.Fatal(err)
	}
	tiers := map[string]string{"opus": "fake/sol:high[1m]", "sonnet": "fake/grok", "haiku": "fake/flash[1m]", "fable": "fake/astra[1m]"}
	gw := New()
	gw.Agents.StandIn = func(agent, model string) string {
		if agent != "claude" {
			return ""
		}
		for _, t := range []string{"opus", "sonnet", "haiku", "fable"} {
			if strings.Contains(strings.ToLower(model), t) {
				return tiers[t]
			}
		}
		return "fake/main"
	}
	ask := func(model, ua string) (int, string) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"`+model+`","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`))
		if ua != "" {
			// Claude Code, known here by its token, as the agents
			// package isn't there to name its User-Agent
			req.Header.Set("User-Agent", ua)
			req.Header.Set("x-api-key", TokenFor("claude"))
		}
		gw.Handler().ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	const cc = "claude-cli/2.1.287 (external, sdk-ts)"
	for asked, want := range map[string]string{
		"claude-haiku-4-5":            "flash",
		"claude-haiku-4-5-20251001":   "flash",
		"claude-haiku-5":              "flash",
		"claude-opus-5":               "sol",
		"claude-opus-5-5":             "sol",
		"claude-opus-5-5[1m]":         "sol",
		"claude-opus-6":               "sol", // no provider's: the tier, at its effort
		"claude-fable-5":              "astra",
		"claude-fable-5-1":            "astra",
		"claude-fable-5-1[1m]":        "astra",
		"claude-sonnet-4-6":           "grok",
		"claude-sonnet-5":             "grok",
		"claude-sonnet-5-5":           "grok",
		"claude-sonnet-5-5-20261001":  "grok",
		"claude-3-5-sonnet-20241022":  "grok",
		"anth/claude-sonnet-5":        "claude-sonnet-5", // a provider's model, picked by name
		"fake/main":                   "main",
		"claude-sonnet-5-5:something": "grok",
	} {
		code, body := ask(asked, cc)
		if code != 200 || modelOf(f.got) != want {
			t.Errorf("%s: %d %s, upstream got %q, want %q", asked, code, body, modelOf(f.got), want)
		}
	}
	// another agent's request for a model magpie serves is sent as asked
	if code, body := ask("claude-sonnet-5", ""); code != 200 || modelOf(f.got) != "claude-sonnet-5" {
		t.Errorf("another agent: %d %s, upstream got %q", code, body, modelOf(f.got))
	}
	// Claude Code not routed through magpie: nothing stands in
	gw.Agents.StandIn = func(string, string) string { return "" }
	if code, body := ask("claude-fable-5-1", cc); code != 200 || modelOf(f.got) != "claude-fable-5-1" {
		t.Errorf("not routed: %d %s, upstream got %q", code, body, modelOf(f.got))
	}
}

func TestModelResolutionClaudeTier(t *testing.T) {
	setHome(t, t.TempDir())
	f := &fake{t: t, ctype: "application/json"}
	setup(t, provider.Anthropic, f)
	s := New()
	s.Agents.StandIn = func(agent, model string) string {
		if agent == "claude" && model == "claude-sonnet-4-6" {
			return "fake/m1"
		}
		return ""
	}
	ask := func(path, model, ua, key string) *httptest.ResponseRecorder {
		f.got, f.path = nil, ""
		f.reply = `{"id":"msg","type":"message","role":"assistant","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`
		if path == "/v1/messages/count_tokens" {
			f.reply = `{"input_tokens":37}`
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", path, strings.NewReader(`{"model":"`+model+`","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("User-Agent", ua)
		req.Header.Set("x-api-key", key)
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/v1/messages", "/v1/messages/count_tokens"} {
		rec := ask(path, "claude-sonnet-4-6:high", "claude-cli/2.1.287", TokenFor("claude"))
		if rec.Code != 200 || f.path != path || modelOf(f.got) != "m1" {
			t.Errorf("%s: %d %s, upstream %s %s", path, rec.Code, rec.Body, f.path, f.got)
		}
		if path == "/v1/messages/count_tokens" && !strings.Contains(rec.Body.String(), "37") {
			t.Errorf("count: %s", rec.Body)
		}
	}
	for _, ua := range []string{"", "Python-urllib/3.12", "anthropic-python/0.75.0"} {
		rec := ask("/v1/messages", "claude-sonnet-4-6", ua, Token)
		if rec.Code != 404 || f.path != "" {
			t.Errorf("unknown model, %q: %d %s, upstream %s", ua, rec.Code, rec.Body, f.got)
		}
		rec = ask("/v1/messages/count_tokens", "claude-sonnet-4-6", ua, Token)
		if rec.Code != 404 || strings.Contains(rec.Body.String(), `"input_tokens"`) || f.path != "" {
			t.Errorf("unknown model while counting, %q: %d %s, upstream %s", ua, rec.Code, rec.Body, f.got)
		}
	}
	if rec := ask("/v1/messages", "claude-sonnet-4-6", "Python-urllib/3.12", TokenFor("codex")); rec.Code != 404 || f.path != "" {
		t.Errorf("another agent: %d %s, upstream %s", rec.Code, rec.Body, f.got)
	}
	if rec := ask("/v1/messages", "m1", "Python-urllib/3.12", Token); rec.Code != 200 || modelOf(f.got) != "m1" {
		t.Errorf("served id: %d %s, upstream %s", rec.Code, rec.Body, f.got)
	}
}

// huangfuyafei on X: OpenMausBot's calls were listed as Claude Code's,
// while OpenBot's showed under its own name. OpenMausBot runs the real
// Claude Code, which sends nothing of OpenMausBot's, so magpie gives its
// engine a key naming it. Its requests are then OpenMausBot's, and still
// Claude Code's for the tiers (claudeTierStandIn) and its helper calls
// (observedKind); Claude Code's own stays Claude Code.
func TestClaudeCodeInsideAnApp(t *testing.T) {
	setHome(t, t.TempDir())
	f := &fake{t: t, ctype: "application/json", reply: `{"id":"msg","type":"message","role":"assistant","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`}
	setup(t, provider.Anthropic, f)
	p, _ := provider.Find("fake")
	p.Models = []string{"main", "flash"}
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	gw := New()
	gw.Agents.StandIn = func(agent, model string) string {
		if agent != "claude" {
			return ""
		}
		return "fake/flash"
	}
	// package agent lists the agents (usage.Agents), and isn't linked here
	was := usage.PluginAgents
	usage.PluginAgents = func() []usage.Known {
		return []usage.Known{{ID: "claude", Names: []string{"claude"}, UA: []string{"claude-cli"}}, {ID: "openmausbot", Names: []string{"openmausbot"}}}
	}
	t.Cleanup(func() { usage.PluginAgents = was })
	const cc = "claude-cli/2.1.300 (external, cli)"
	ask := func(ua, key string) (*http.Request, int, string) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"claude-haiku-4-5-20251001","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("x-api-key", key)
		gw.Handler().ServeHTTP(rec, req)
		return req, rec.Code, rec.Body.String()
	}
	for _, c := range []struct{ ua, key, agent string }{
		{cc, TokenFor("openmausbot"), "openmausbot"},
		{cc, Token, "claude"},
		{cc, TokenFor("claude"), "claude"},
	} {
		req, code, body := ask(c.ua, c.key)
		if got := agentOf(req); got != c.agent {
			t.Errorf("%s: agent %q, want %q", c.key, got, c.agent)
		}
		if code != 200 || modelOf(f.got) != "flash" {
			t.Errorf("%s: %d %s, upstream got %q, want the haiku tier", c.key, code, body, modelOf(f.got))
		}
		if k := observedKind(claudeCodeAs(req, agentOf(req)), "", []byte(`{"max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`)); k != "auxiliary" {
			t.Errorf("%s: a helper call's kind %q", c.key, k)
		}
	}
	// an app's own client under its key, not Claude Code: no tier
	req, _, _ := ask("ai-sdk/anthropic/2.0.0", TokenFor("openmausbot"))
	if claudeCodeInside(req, agentOf(req)) {
		t.Error("an app's own client taken for Claude Code")
	}
	// Claude Desktop's Code tab keeps its own handling
	req, _, _ = ask(cc, TokenFor("claude-desktop"))
	if claudeCodeInside(req, "claude-desktop") {
		t.Error("Claude Desktop taken for Claude Code inside an app")
	}
}
