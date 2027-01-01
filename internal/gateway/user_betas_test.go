package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// betaRelay is an Anthropic endpoint that turns away betas it doesn't
// know, as Bedrock does, and keeps the anthropic-beta lines of each request.
type betaRelay struct {
	mu      sync.Mutex
	refuses []string
	seen    [][]string
	// copilot words the refusal as Copilot's Messages API does
	copilot bool
}

func (b *betaRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.Copy(io.Discard, r.Body)
	b.mu.Lock()
	b.seen = append(b.seen, slices.Clone(r.Header.Values("Anthropic-Beta")))
	b.mu.Unlock()
	var bad []string
	for _, v := range r.Header.Values("Anthropic-Beta") {
		for _, x := range strings.Split(v, ",") {
			if x = strings.TrimSpace(x); slices.Contains(b.refuses, x) {
				bad = append(bad, "`"+x+"`")
			}
		}
	}
	if len(bad) > 0 && b.copilot {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"unsupported beta header(s): `+strings.ReplaceAll(strings.Join(bad, ", "), "`", "")+`","code":"invalid_request_body"}}`)
		return
	}
	if len(bad) > 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"Unexpected value(s) `+strings.Join(bad, ", ")+" for the `anthropic-beta` header.\"}}")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"m1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":1}}`)
}

func (b *betaRelay) last() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seen[len(b.seen)-1]
}

func TestUserBetasMergeWithTheAgents(t *testing.T) {
	fresh(t)
	up := &betaRelay{refuses: []string{"redact-thinking-2026-02-12", "my-refused-2026-01-01"}}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Anthropic: srv.URL,
		Models:  []string{"claude-opus-5-5"},
		Headers: map[string]string{"anthropic-beta": "fine-grained-tool-streaming-2025-05-14, ,claude-code-20250219,my-refused-2026-01-01"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	ask := func() {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/messages?beta=true", strings.NewReader(
			`{"model":"relay/claude-opus-5-5","max_tokens":20,"messages":[{"role":"user","content":"ping"}]}`))
		req.Header.Set("User-Agent", "claude-cli/2.1.289 (external, cli)")
		req.Header.Set("anthropic-beta", "claude-code-20250219,context-1m-2025-08-07,redact-thinking-2026-02-12")
		s.Handler().ServeHTTP(rec, req)
		checkReply(t, rec.Code, rec.Body.String(), 400, "Unexpected value(s) `redact-thinking-2026-02-12`, `my-refused-2026-01-01`")
	}
	want := []string{"claude-code-20250219,context-1m-2025-08-07,redact-thinking-2026-02-12,fine-grained-tool-streaming-2025-05-14,my-refused-2026-01-01"}
	for i := 1; i <= 2; i++ {
		ask()
		up.check(t, i, want)
	}
}

func (b *betaRelay) check(t *testing.T, n int, want []string) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.seen) != n || !slices.Equal(b.seen[n-1], want) {
		t.Fatalf("after %d requests, got %q, want one call per request with %q", n, b.seen, want)
	}
}

func TestCopilotUnsupportedBetasReachTheClient(t *testing.T) {
	fresh(t)
	up := &betaRelay{copilot: true, refuses: []string{"tool-search-tool-2025-10-19", "effort-2025-11-24"}}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Anthropic: srv.URL,
		Models: []string{"claude-opus-5-5"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	ask := func() {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/messages?beta=true", strings.NewReader(
			`{"model":"relay/claude-opus-5-5","max_tokens":20,"messages":[{"role":"user","content":"ping"}],"tools":[{"name":"mcp__big__tool_7","input_schema":{"type":"object"},"defer_loading":true}]}`))
		req.Header.Set("User-Agent", "claude-cli/2.1.309 (external, claude-desktop-3p, agent-sdk/0.3.309)")
		req.Header.Set("anthropic-beta", "claude-code-20250219,interleaved-thinking-2025-05-14,tool-search-tool-2025-10-19,effort-2025-11-24")
		s.Handler().ServeHTTP(rec, req)
		checkReply(t, rec.Code, rec.Body.String(), 400, "unsupported beta header(s): tool-search-tool-2025-10-19, effort-2025-11-24")
	}
	want := []string{"claude-code-20250219,interleaved-thinking-2025-05-14,tool-search-tool-2025-10-19,effort-2025-11-24"}
	for i := 1; i <= 2; i++ {
		ask()
		up.check(t, i, want)
	}
}

// A request with no betas of its own sends the user's alone.
func TestUserBetasAlone(t *testing.T) {
	fresh(t)
	up := &betaRelay{}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Anthropic: srv.URL,
		Models: []string{"claude-opus-5-5"}, Headers: map[string]string{"Anthropic-Beta": "context-1m-2025-08-07"}}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(
		`{"model":"relay/claude-opus-5-5","max_tokens":20,"messages":[{"role":"user","content":"ping"}]}`))
	New().Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if got := up.last(); !slices.Equal(got, []string{"context-1m-2025-08-07"}) {
		t.Fatalf("betas sent %q", got)
	}
}

// Claude Code signed in to claude.ai asks oauth-2025-04-20 with its
// sign-in, which magpie never passes on: a provider gets the other betas,
// as Claude Code with magpie's key asks them, and an oauth beta the user
// set on the provider (header.anthropic-beta) still goes.
func TestSignInBetaStaysWithMagpie(t *testing.T) {
	fresh(t)
	up := &betaRelay{}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	for _, p := range []provider.Provider{
		{ID: "relay", Name: "Relay", Key: "k", Anthropic: srv.URL, Models: []string{"claude-opus-5-5"}},
		{ID: "own", Name: "Own", Key: "k", Anthropic: srv.URL, Models: []string{"claude-opus-5-5"}, Headers: map[string]string{"anthropic-beta": "oauth-2025-04-20"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	s := New()
	ask := func(model, betas string) []string {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/messages?beta=true", strings.NewReader(
			`{"model":"`+model+`","max_tokens":20,"messages":[{"role":"user","content":"ping"}]}`))
		req.Header.Set("User-Agent", "claude-cli/2.1.290 (external, cli)")
		req.Header.Set("Authorization", "Bearer sk-ant-oat01-"+strings.Repeat("a", 24)) // made up, of a sign-in's shape
		req.Header.Set("anthropic-beta", betas)
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		return up.last()
	}
	for _, c := range []struct {
		model, asked string
		want         []string
	}{
		{"relay/claude-opus-5-5", "claude-code-20250219,oauth-2025-04-20,interleaved-thinking-2025-05-14", []string{"claude-code-20250219,interleaved-thinking-2025-05-14"}},
		{"relay/claude-opus-5-5", "oauth-2025-04-20", nil},
		{"own/claude-opus-5-5", "claude-code-20250219,oauth-2025-04-20", []string{"claude-code-20250219,oauth-2025-04-20"}},
	} {
		if got := ask(c.model, c.asked); !slices.Equal(got, c.want) {
			t.Errorf("%s asked %q: sent %q, want %q", c.model, c.asked, got, c.want)
		}
	}
}
