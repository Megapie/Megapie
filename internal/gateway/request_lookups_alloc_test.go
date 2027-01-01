package gateway

import (
	"net/http"
	"net/netip"
	"testing"
)

func TestLegacyPeerDiagnostics(t *testing.T) {
	for msg, want := range map[string]bool{
		"This reply was stopped: the model's reasoning was stuck in a loop, its last 100 lines":                true,
		"This reply was stopped: the model's tool call was stuck writing blank space, its last 100 characters": true,
		"这条回复已停止：模型的工具调用陷入了循环，最近 100 个字符":                                                                      true,
		"This reply was stopped: quota exceeded (HTTP 429)":                                                    false,
		"这条回复已停止：超过限额":                                                                                         false,
	} {
		if magpieSaid(msg) != want {
			t.Errorf("local diagnostic %q, want %v", msg, want)
		}
	}
}

func TestRequestLookupsAllocateNothing(t *testing.T) {
	h := http.Header{}
	h.Set("User-Agent", "codex_cli_rs/0.80.0")
	h.Set("Originator", "codex_cli_rs")
	h.Set("X-Codex-Turn-Metadata", `{"turn_id":"t-1"}`)
	h.Set("X-Forwarded-For", "203.0.113.9")
	empty := http.Header{}
	named := http.Header{}
	named.Set("session_id", "s-1")
	named.Set("x-claude-code-agent-id", "agent-1")
	named.Set("x-claude-code-parent-agent-id", "agent-0")
	if sessionOf(named) != "s-1" || nativeSessionOf(named) != "s-1" {
		t.Fatalf("session_id not found: %q %q", sessionOf(named), nativeSessionOf(named))
	}
	if a, p := subagentOf(named); a != "agent-1" || p != "agent-0" {
		t.Fatalf("subagent %q of %q", a, p)
	}
	grok := http.Header{}
	grok.Set(grokSessionHeader, "g-1")
	grok.Set("x-grok-conv-id", "turn-summary-1")
	if v := sessionOf(grok); v != "" {
		t.Fatalf("Grok's summary named session %q", v)
	}
	grok.Set("x-grok-conv-id", "g-1")
	if v := sessionOf(grok); v != "g-1" {
		t.Fatalf("Grok's turn named session %q", v)
	}
	if !codexNamed(h) || forwardedFor(&http.Request{Header: h}, netip.MustParseAddr("10.0.0.1")) == "" {
		t.Fatal("Codex's headers not read")
	}
	notice := `{"error":{"message":"Your credit balance is too low"}}`
	for name, f := range map[string]func(){
		"sessionOf":       func() { sessionOf(h); sessionOf(empty); sessionOf(named) },
		"nativeSessionOf": func() { nativeSessionOf(h) },
		"subagentOf":      func() { subagentOf(named) },
		"callKind":        func() { callKind(h) },
		"codexNamed":      func() { codexNamed(h); hostedCodex(h) },
		"dshCompacts":     func() { dshCompacts(h) },
		"magpieSaid":      func() { magpieSaid(notice) },
	} {
		if n := testing.AllocsPerRun(50, f); n != 0 && !raceOn {
			t.Errorf("%s: %.0f allocations, want 0", name, n)
		}
	}
}
