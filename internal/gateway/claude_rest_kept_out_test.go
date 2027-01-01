package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// keptOut is what claude-limits.json keeps for user: until when the
// switch holds the account out, and why.
func keptOut(t *testing.T, user string) (time.Time, string, bool) {
	t.Helper()
	var m map[string]struct {
		Until time.Time `json:"until"`
		Said  string    `json:"said"`
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(provider.Path()), "claude-limits.json"))
	if err != nil {
		return time.Time{}, "", false
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("claude-limits.json: %v", err)
	}
	s, ok := m[strings.ToLower(user)]
	return s.Until, s.Said, ok
}

// refusingClaude puts in PATH a Claude Code signed in to a@example.com
// whose every turn is refused for the account's week, as Claude Code 2.1
// tells it in -p (the rate_limit_info of the owner's 11-10 refusal, ids
// redacted), the reset at resets.
func refusingClaude(t *testing.T, resets time.Time) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for Claude Code")
	}
	fresh(t)
	home := os.Getenv("HOME")
	os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), mustJSON(map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": "tok-a", "refreshToken": "r", "expiresAt": time.Now().Add(8 * time.Hour).UnixMilli(), "subscriptionType": "max"}}), 0o600)
	os.WriteFile(filepath.Join(home, ".claude.json"), mustJSON(map[string]any{
		"oauthAccount": map[string]any{"emailAddress": "a@example.com", "accountUuid": "u-a"}}), 0o600)
	r := strconv.FormatInt(resets.Unix(), 10)
	shanghai := time.FixedZone("CST", 8*3600)
	words := "You'\"'\"'ve hit your weekly limit · resets " + resets.In(shanghai).Format("Jan 2 at 3pm") + " (Asia/Shanghai)"
	bin := t.TempDir()
	testenv.Program(t, filepath.Join(bin, "claude"), `#!/bin/sh
case "$1" in auth) exit 1;; esac
if [ "$2" = "/usage" ]; then exit 1; fi
while read -r line; do
  echo '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":`+r+`,"rateLimitType":"seven_day","overageStatus":"rejected","overageDisabledReason":"org_level_disabled","isUsingOverage":false},"uuid":"u","session_id":"s"}'
  echo '{"type":"assistant","message":{"id":"m","model":"<synthetic>","role":"assistant","content":[{"type":"text","text":"`+words+`"}]},"error":"rate_limit"}'
  echo '{"type":"result","subtype":"success","is_error":true,"result":"`+words+`"}'
done
`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	provider.ForgetAccounts()
	t.Cleanup(provider.ForgetAccounts)
}

func TestClaudeBridgeDirectRefusalDoesNotRest(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run("stream="+strconv.FormatBool(stream), func(t *testing.T) {
			resets := time.Now().Add(49 * time.Hour).Truncate(time.Hour)
			refusingClaude(t, resets)
			s := New()
			t.Cleanup(s.subscription.abortAll)
			body := `{"model":"claude/claude-sonnet-5","max_tokens":100,"stream":` + strconv.FormatBool(stream) + `,"messages":[{"role":"user","content":"hi"}]}`
			done := make(chan struct{})
			rec := httptest.NewRecorder()
			go func() {
				defer close(done)
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
			}()
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("no answer")
			}
			if rec.Code != 429 || !strings.Contains(rec.Body.String(), "weekly limit") || !strings.Contains(rec.Body.String(), "resets") {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			if until, said, ok := keptOut(t, "a@example.com"); ok {
				t.Fatalf("unexpected account switch hold until %v: %s", until, said)
			}
			c := candidate{p: provider.Provider{ID: "claude", Account: &provider.Account{Agent: "claude", User: "a@example.com"}}}
			if rested, ok := restingOf(c); ok {
				t.Fatalf("direct refusal set a gateway hold: %+v", rested)
			}
		})
	}
}

// A Claude account Claude Code said is out for Fable alone (the warm-up's
// or a /usage run's "You've hit your Fable limit", kept in
// claude-limits.json) is full for the gateway's Fable requests till that
// reset, and goes behind the accounts with room; for Opus it is not.
func TestClaudeFamilyOutFullForThatFamily(t *testing.T) {
	fresh(t)
	resets := time.Now().Add(30 * time.Hour).Truncate(time.Second)
	provider.NoteClaudeModelOut("f@example.com", "claude-fable-5-1", resets, "Claude Code: You've hit your Fable limit", true)
	acct := func(model string) candidate {
		return candidate{p: provider.Provider{ID: "claude", Account: &provider.Account{Agent: "claude", User: "F@example.com"}}, model: model, rest: "claude"}
	}
	now := time.Now()
	if got := ptrTo(acct("claude-fable-5-1[1m]")).full(now); !got.Equal(resets) {
		t.Fatalf("Fable full till %v, want %v", got, resets)
	}
	if got := ptrTo(acct("claude-opus-5-5")).full(now); !got.IsZero() {
		t.Fatalf("Opus full till %v, want not full", got)
	}
	// another vendor's account of the same name is not Claude's
	other := candidate{p: provider.Provider{ID: "x", Account: &provider.Account{Agent: "codex", User: "f@example.com"}}, model: "claude-fable-5-1", rest: "x"}
	if got := other.full(now); !got.IsZero() {
		t.Fatalf("a Codex account full till %v", got)
	}
}
