package gateway

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/claudetui"
	"github.com/yetone/magpie/internal/testenv"
	"github.com/yetone/magpie/internal/usage"
)

func TestClaudeSubscriptionRunExitedMidReplyFails(t *testing.T) {
	start := `    echo '{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1","model":"claude-sonnet-5","usage":{"input_tokens":3,"cache_creation_input_tokens":900}}}}'
`
	text := start + `    echo '{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}'
    echo '{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"half an ans"}}}'
`
	asks := []struct{ path, body string }{
		{"/v1/messages", `{"model":"claude/claude-sonnet-5","max_tokens":50,"stream":%v,"messages":[{"role":"user","content":"ping"}]}`},
		{"/v1/chat/completions", `{"model":"claude/claude-sonnet-5","stream":%v,"messages":[{"role":"user","content":"ping"}]}`},
		{"/v1/responses", `{"model":"claude/claude-sonnet-5","stream":%v,"input":[{"role":"user","content":[{"type":"input_text","text":"ping"}]}]}`},
	}
	// what each protocol's stream ends a reply with, and fails one with
	ends := map[string][2]string{
		"/v1/messages":         {"event: message_stop", "event: error"},
		"/v1/chat/completions": {"data: [DONE]", `"error":{`},
		"/v1/responses":        {"response.completed", "response.failed"},
	}
	for _, tui := range []bool{false, true} {
		for _, cut := range []string{"start", "text"} {
			for _, ask := range asks {
				for _, stream := range []bool{true, false} {
					t.Run(fmt.Sprintf("tui=%v/%s/%s/stream=%v", tui, cut, ask.path, stream), func(t *testing.T) {
						first := start
						if cut == "text" {
							first = text
						}
						log := claudeSubscriptionFirstSays(t, first+"    exit 0\n")
						helped := filepath.Join(t.TempDir(), "helped")
						if tui {
							// the interactive mode, its helper a stand-in
							// running the Claude Code it was handed
							claudeTUIRuns = true
							t.Cleanup(func() { claudeTUIRuns = false })
							helper := filepath.Join(t.TempDir(), "magpie")
							testenv.Program(t, helper, "#!/bin/sh\n[ \"$1\" = \""+claudetui.Command+"\" ] || exit 9\necho start >> '"+helped+"'\nshift; claude=$1; shift\nexec \"$claude\" \"$@\"\n")
							claudeTUIHelper = helper
							t.Cleanup(func() { claudeTUIHelper = "" })
						}
						s := New()
						t.Cleanup(s.subscription.abortAll)
						code, reply := sendTo(s, ask.path, fmt.Sprintf(ask.body, stream))
						b, _ := os.ReadFile(log)
						runs := strings.Join(strings.Fields(string(b)), ",")
						if tui {
							if n := helperStarts(helped); n != strings.Count(runs, ",")+1 {
								t.Fatalf("the helper started %d times for runs %q", n, runs)
							}
						}
						if cut == "text" && stream {
							// the words so far went out; the reply fails
							// where it was cut, and no other run tells it
							// again under them
							end := ends[ask.path]
							if code != 200 || !strings.Contains(reply, "half an ans") || !strings.Contains(reply, end[1]) ||
								strings.Contains(reply, end[0]) || strings.Contains(reply, "pong") || runs != "own" {
								t.Fatalf("status %d (runs %q):\n%s", code, runs, reply)
							}
							if !strings.Contains(reply, "exited before it ended its reply") {
								t.Fatalf("the error doesn't say why:\n%s", reply)
							}
							return
						}
						if code != 502 || !strings.Contains(reply, "exited before it ended its reply") || strings.Contains(reply, "half an ans") || strings.Contains(reply, "pong") || runs != "own" {
							t.Fatalf("status %d (runs %q):\n%s", code, runs, reply)
						}
						r := lastRoute(s)
						if len(r.Tries) != 1 || r.Tries[0].Status != 502 || !strings.Contains(r.Tries[0].Error, "exited before it ended its reply") {
							t.Fatalf("tries: %+v", r.Tries)
						}
						// what the cut try billed keeps its row (d2a83de61)
						var rows []usage.Record
						for deadline := time.Now().Add(10 * time.Second); len(rows) == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
							for _, u := range usage.Load(time.Time{}) {
								if u.RouteID == r.ID {
									rows = append(rows, u)
								}
							}
						}
						if len(rows) != 1 || rows[0].HandedOn || rows[0].Status != 502 || rows[0].Tries != 0 || rows[0].ProviderAccount != "me@example.com" || rows[0].CacheWrite != 900 {
							t.Fatalf("the cut try's row: %+v", rows)
						}
					})
				}
			}
		}
	}
}
