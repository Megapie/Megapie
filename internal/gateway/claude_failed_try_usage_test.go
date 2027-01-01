package gateway

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/usage"
)

func TestClaudeSubscriptionFailedTryKeepsItsTokens(t *testing.T) {
	start := `    echo '{"type":"stream_event","event":{"type":"message_start","message":{"id":"m1","model":"claude-sonnet-5","usage":{"input_tokens":3,"cache_creation_input_tokens":90000}}}}'
`
	failed := `    echo '{"type":"result","subtype":"success","is_error":true,"api_error_status":529,"result":"API Error: 529 overloaded"}'
`
	for _, billed := range []bool{true, false} {
		for _, stream := range []bool{true, false} {
			t.Run(fmt.Sprintf("billed=%v/stream=%v", billed, stream), func(t *testing.T) {
				first := failed
				if billed {
					first = start + failed
				}
				log := claudeSubscriptionFirstSays(t, first)
				s := New()
				body, _ := json.Marshal(map[string]any{"model": "claude/claude-sonnet-5", "max_tokens": 50, "stream": stream,
					"messages": []map[string]any{{"role": "user", "content": "ping"}}})
				code, reply := sendTo(s, "/v1/messages", string(body))
				b, _ := os.ReadFile(log)
				if code != 529 || !strings.Contains(reply, "529 overloaded") || strings.Join(strings.Fields(string(b)), ",") != "own" {
					t.Fatalf("status %d: %s (runs %q)", code, reply, b)
				}
				route := lastRoute(s).ID
				var rows []usage.Record
				deadline := time.Now().Add(10 * time.Second)
				for {
					rows = rows[:0]
					for _, u := range usage.Load(time.Time{}) {
						if u.RouteID == route {
							rows = append(rows, u)
						}
					}
					if len(rows) > 0 || time.Now().After(deadline) {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				if len(rows) != 1 {
					t.Fatalf("one failed call: %+v", rows)
				}
				h := rows[0]
				if h.ProviderAccount != "me@example.com" || h.Status != 529 || h.Tries != 0 || len(lastRoute(s).Tries) != 1 || h.HandedOn {
					t.Fatalf("wrong account or result: %+v", h)
				}
				if billed {
					if h.CacheWrite != 90000 || h.Input != 3 {
						t.Fatalf("lost billed usage: %+v", h)
					}
				} else if h.Input+h.Output+h.CacheRead+h.CacheWrite != 0 {
					t.Fatalf("billed nothing: %+v", h)
				}
				tot := usage.NewPricer()(rows)
				if tot.Calls != 1 || tot.Errors != 1 || tot.Retried != 0 || tot.CacheWrite != h.CacheWrite {
					t.Fatalf("totals: %+v", tot)
				}
			})
		}
	}
}
