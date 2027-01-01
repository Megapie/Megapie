package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCommandCodeCompactPreservesRelayRefusal(t *testing.T) {
	const request = `{"model":"fake/m1","stream":true,"store":false,"prompt_cache_key":"relay-retry","input":[{"type":"agent_message","author":"/root","recipient":"/root/research","content":[{"type":"input_text","text":"Keep only the count of two apples."}]},{"type":"compaction_trigger"}]}`
	refusal := strings.Replace(commandCodeInputOnly, " (HTTP 400)", " (HTTP 400) (HTTP 400)", 1)
	for _, tc := range []struct {
		name  string
		local bool
	}{
		{"text accepted", false},
		{"text refused too", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{t: t, reply: wholeSummary(provider.Responses)}
			f.refuse = func(b []byte) (int, string) {
				if tc.local || !strings.Contains(string(b), "This is the conversation so far") {
					return 400, refusal
				}
				return 0, ""
			}
			setup(t, provider.Responses, f)
			s := New()
			for i := range 4 {
				rec := codexPostTo(s, request)
				if rec.Code != 400 || rec.Body.String() != refusal || f.calls != i+1 || commandCodeTakes(t, f.got) || !strings.Contains(string(f.got), "Keep only the count of two apples.") {
					t.Fatalf("turn %d: %d %s after %d calls, asked %s", i+1, rec.Code, rec.Body, f.calls, f.got)
				}
			}
			t.Logf("%d compactions, %d model requests", 4, f.calls)
		})
	}
}
