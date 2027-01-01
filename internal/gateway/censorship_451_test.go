package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// StepFun's safety filter refuses with HTTP 451 and the type
// censorship_blocked. The refusal goes to the client, the next member is
// not asked, and nobody rests.
func TestCensorshipBlocked451GoesToTheClient(t *testing.T) {
	const blocked = `{"error":{"type":"censorship_blocked","message":"The content you provided or machine outputted is blocked."}}`
	for _, ask := range []struct {
		name string
		body string
	}{
		{"whole", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`},
		{"stream", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
	} {
		t.Run(ask.name, func(t *testing.T) {
			fresh(t)
			a := &scripted{replies: []reply{{451, "", blocked}}}
			b := &scripted{replies: []reply{{200, "", chatOK}}}
			scriptedOn(t, "a", provider.Chat, a)
			scriptedOn(t, "b", provider.Chat, b)
			orderedTestGroup(t, "m", "a/m", "b/m")
			s := New()
			code, body := sendTo(s, "/v1/chat/completions", ask.body)
			if code != 451 || !strings.Contains(body, "censorship_blocked") || strings.Contains(body, "hello") || a.n != 1 || b.n != 0 {
				t.Fatalf("%s: %d %s (a %d, b %d)", ask.name, code, body, a.n, b.n)
			}
			r := s.trace.routes[len(s.trace.routes)-1]
			if len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Rest != nil || r.Status != 451 {
				t.Fatalf("%s: tries: %+v", ask.name, r.Tries)
			}
			if s.resting("a") {
				t.Fatal("a censorship refusal set the member aside")
			}
		})
	}
}

// The refusal read from the error object itself, as settle reads it.
func TestCensorshipBlockedIsAPolicyRefusal(t *testing.T) {
	note, ok := policyRefusal([]byte(`{"error":{"type":"censorship_blocked","message":"The content you provided or machine outputted is blocked."}}`))
	if !ok || !strings.Contains(note, "censorship_blocked") {
		t.Fatalf("policyRefusal: %q, %v", note, ok)
	}
}
