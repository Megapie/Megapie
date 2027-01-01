package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/codexsummary"
	"github.com/yetone/magpie/internal/provider"
)

func TestFailedCompactionDoesNotReturnLocalContext(t *testing.T) {
	agents := "# AGENTS.md instructions for C:\\work\n\n<INSTRUCTIONS>\n" + strings.Repeat("always run the linter. ", 4000) + "\n</INSTRUCTIONS>"
	env := "<environment_context>\n  <cwd>C:\\work</cwd>\n  <shell>powershell</shell>\n</environment_context>"
	part := func(text string) map[string]any { return map[string]any{"type": "input_text", "text": text} }
	user := func(parts ...map[string]any) map[string]any {
		return map[string]any{"type": "message", "role": "user", "content": parts}
	}
	before, _ := codexsummary.Message(codexsummary.Encrypted("earlier: the parser was split in two"))
	input := []any{
		before,
		user(part(agents), part(env)),
		user(part("fix the login bug")),
		map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "I fixed main.go"}}},
		user(part("<turn_aborted>\nThe user interrupted.\n</turn_aborted>")),
		user(part("<system-reminder>be brief</system-reminder>\nnow add a test")),
	}
	input = append(input, map[string]any{"type": "compaction_trigger"})
	body, err := json.Marshal(map[string]any{"model": "fake/m1", "stream": true, "input": input})
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{t: t, code: 404, ctype: "application/json", reply: relay404}
	setup(t, provider.Responses, f)
	rec := codexPostTo(New(), string(body))
	for _, want := range []string{"earlier: the parser was split in two", "fix the login bug", "now add a test", "I fixed main.go"} {
		if !strings.Contains(string(f.got), want) {
			t.Errorf("upstream missed %q", want)
		}
	}
	if f.calls != 1 || rec.Code != 404 || rec.Body.String() != relay404 || strings.Contains(rec.Body.String(), "encrypted_content") {
		t.Fatalf("%d requests, %d %.200s", f.calls, rec.Code, rec.Body)
	}
}
