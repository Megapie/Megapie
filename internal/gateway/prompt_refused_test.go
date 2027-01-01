package gateway

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestPromptRefusalRestsNobody(t *testing.T) {
	refusalOf := func(status int, said string) func(w http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			io.WriteString(w, said)
		}
	}
	const autoclaw406 = `{"error":{"message":"406 Not Acceptable — AutoClaw refuses chats whose system prompt carries another agent's identity line (Claude Code, Claude Agent SDK, Codex, opencode, Cursor, Cline, Qwen Code, ZCode, Grok CLI, pi, DeepSeek Harness, Hermes Agent); this plugin rewrites the ones it knows, so an unknown one needs another provider in this group","type":"permission_error","code":null}}`
	for _, x := range []struct {
		name   string
		status int
		said   string
		word   string   // what the refusal passed on says
		also   []string // the second account refuses too
	}{
		{"next answers", 400, `{"code":11128,"msg":"Illegal API invocation from an unapproved channel"}`, "unapproved channel", nil},
		{"nobody left", 400, `{"code":11128,"msg":"Illegal API invocation from an unapproved channel"}`, "unapproved channel", []string{"acct-2"}},
		{"AutoClaw's 406, next answers", 406, autoclaw406, "identity line", nil},
		{"AutoClaw's 406, nobody left", 406, autoclaw406, "identity line", []string{"acct-2"}},
	} {
		refuse := refusalOf(x.status, x.said)
		t.Run(x.name, func(t *testing.T) {
			codexSignedIn(t, "spare@example.com")
			if err := provider.SetRouting("codex", provider.Ordered); err != nil {
				t.Fatal(err)
			}
			var tried []string
			chatgptRefusing(t, &tried, refuse, x.also...)
			s := New()
			code, body := codexAskOn(s, `{"model":"gpt-5.5","stream":true,"input":"ping"}`)
			if strings.Join(tried, ",") != "acct-1" {
				t.Fatalf("tried %v", tried)
			}
			r := lastRoute(s)
			if len(r.Tries) != 1 || r.Tries[0].Fail != failPrompt || r.Tries[0].Rest != nil {
				t.Fatalf("tries: %+v", r.Tries)
			}
			if code != x.status || body != x.said || !strings.Contains(body, x.word) {
				t.Fatalf("status %d: %s; tries %+v", code, body, r.Tries)
			}
			for _, c := range []string{"codex", "codex@me@example.com", "codex@spare@example.com"} {
				if _, ok := restOf(c); ok {
					t.Fatalf("%s set aside by a prompt the vendor turns away", c)
				}
			}
		})
	}
}
