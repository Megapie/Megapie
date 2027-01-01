package cli

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
	stats "github.com/yetone/magpie/internal/usage"
)

// Each model as magpie usage prints it, "<provider>/<model>", is one that
// --model takes, for that provider's calls of it alone; its id alone is any
// provider's.
func TestUsageModelAsPrinted(t *testing.T) {
	groupsHome(t)
	now := holdUsageClock(t, time.Date(2026, 9, 30, 12, 0, 0, 0, time.Local))
	at := func(n int) time.Time { return now.Add(-time.Duration(n) * time.Minute) }
	n := 0
	for _, of := range []struct {
		provider, model string
		calls           int
	}{{"a", "GLM-5.3", 1}, {"b", "GLM-5.3", 2}, {"openrouter", "z-ai/GLM-5.3", 3}, {"a", "auto", 4}} {
		for range of.calls {
			n++
			stats.Append(stats.Record{Time: at(n), Agent: "codex", Provider: of.provider, Model: of.model, Input: 10, Status: 200})
		}
	}
	// and five calls an agent made on its own
	old := stats.LogCalls
	stats.LogCalls = func(time.Time) (cs []sessions.Call) {
		for i := range 5 {
			cs = append(cs, sessions.Call{Time: at(100 + i), Agent: "claude", Model: "claude-opus-5-5", Session: "s", Input: 10, Output: 1})
		}
		return cs
	}
	t.Cleanup(func() { stats.LogCalls = old })
	usage := func(args ...string) string {
		t.Helper()
		var b strings.Builder
		if err := usageTo(&b, append(append([]string{"usage"}, args...), "today")); err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		return b.String()
	}
	row := regexp.MustCompile(`(?m)^  (\S.*?)\s+\d+%\s+\S+\s+(\d+ calls?)`)
	names := 0
	for _, table := range strings.Split(usage(), "\n  models\n")[1:] {
		table, _, _ = strings.Cut(table, "\n\n")
		for _, m := range row.FindAllStringSubmatch(table, -1) {
			names++
			if got := usage("--model", m[1]); !strings.Contains(got, " "+m[2]+" ") {
				t.Errorf("printed as %q with %s; --model %q gives:\n%s", m[1], m[2], m[1], got)
			}
		}
	}
	if names != 5 {
		t.Errorf("%d models printed, want 5:\n%s", names, usage())
	}
	if got := usage("--model", "glm-5.3"); !strings.Contains(got, " 3 calls ") {
		t.Errorf("a's call and b's two of glm-5.3 by its id alone:\n%s", got)
	}
}
