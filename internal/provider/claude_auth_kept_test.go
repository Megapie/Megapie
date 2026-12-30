package provider

import (
	"strings"
	"testing"
)

// TestClaudeSignedOutKeepsWhatItParsed: claudeSignedOut and
// claudeLoginVersion run for every saved Claude account on each Providers
// poll, and read a sign-in they have read before without parsing it again,
// while a sign-in changed since is read anew.
func TestClaudeSignedOutKeepsWhatItParsed(t *testing.T) {
	auth := []byte(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-` + strings.Repeat("a", 100) +
		`","refreshToken":"sk-ant-ort01-b","expiresAt":1,"scopes":["user:inference","user:profile"],"subscriptionType":"max"},"mcpOAuth":{"x":{"accessToken":"m"}}}`)
	l := savedLogin{Agent: "claude", User: "a@example.com", Auth: auth, Lapsed: claudeAuthLapse, Refused: "old"}
	parsed := allocatedBy(func() {
		c, _ := parseClaudeCredentials(auth)
		_ = c.version()
		_, _ = parseClaudeCredentials(auth)
	})
	read := allocatedBy(func() { _ = claudeSignedOut(l) })
	if read*4 > parsed {
		t.Fatalf("claudeSignedOut allocated %d bytes, parsing the sign-in %d", read, parsed)
	}
	if got := claudeSignedOut(l); got != "" {
		t.Fatalf("a credential other than the refused one reads %q", got)
	}
	c, _ := parseClaudeCredentials(auth)
	l.Refused = c.version()
	if got := claudeSignedOut(l); got != claudeAuthLapse {
		t.Fatalf("the refused credential reads %q", got)
	}
	// signed in again: its new credential isn't the one refused
	l.Auth = []byte(strings.Replace(string(auth), "ort01-b", "ort01-c", 1))
	if got := claudeSignedOut(l); got != "" {
		t.Fatalf("a credential changed since reads %q", got)
	}
	l.Lapsed, l.Refused, l.Auth = "", "", []byte(`{"claudeAiOauth":{"accessToken":""}}`)
	if got := claudeSignedOut(l); got != claudeGoneLapse {
		t.Fatalf("an emptied sign-in reads %q", got)
	}
}

// allocatedBy is how many bytes a call of f allocates, the fewest of
// leastBytes' five rounds of ten: one round counts whatever another
// goroutine (a watcher or poll an earlier test left) allocated meanwhile
// (#5435: with one injected, a single round was red 5 times in 160).
func allocatedBy(f func()) uint64 {
	f()
	return leastBytes(10, f)
}

// A lapse saved by a version that called itself magpie is this one's.
func TestLapseSavedUnderTheOldName(t *testing.T) {
	ls, err := parseLogins([]byte(`[{"agent":"claude","user":"a@example.com","lapsed":"Claude Code could not authenticate this account; sign in again in magpie"}]`))
	if err != nil || len(ls) != 1 || ls[0].Lapsed != claudeAuthLapse {
		t.Fatalf("read %+v, %v", ls, err)
	}
}
