package sessions

import (
	"sync"
	"testing"
)

// Real Claude Code subagent lines (agent-<id>.jsonl), their words and ids
// replaced: a hook's progress line, which comes before the task, and the
// user line that gives the task.
func ccHookLine(n int) string {
	return `{"parentUuid":null,"isSidechain":true,"agentId":"b2","type":"progress","data":{"type":"hook_progress","hookEvent":"SessionStart","hookName":"SessionStart:startup","command":"hook"},"timestamp":"2026-09-20T10:05:0` + string(rune('0'+n%10)) + `.000Z","uuid":"h` + string(rune('a'+n%26)) + `","userType":"external"}` + "\n"
}

// scansOf counts the scans of the file at path from here on.
func scansOf(t *testing.T, path string) func() int {
	t.Helper()
	var mu sync.Mutex
	n := 0
	scanHook = func(p string, _ int64) {
		if p == path {
			mu.Lock()
			n++
			mu.Unlock()
		}
	}
	t.Cleanup(func() { scanHook = nil })
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		c := n
		n = 0
		return c
	}
}
