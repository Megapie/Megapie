package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
)

func TestResponsesGroupEnd(t *testing.T) {
	const intro = "event: response.created\ndata: " + `{"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}` + "\n\n"
	const comp = `{"type":"compaction","id":"cmp_A","encrypted_content":"opaque-test"}`
	const msg = `{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"fine"}]}`
	const end = "event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[`
	done := func(item string) string {
		return end + item + `],"usage":{"input_tokens":20,"output_tokens":3}}}` + "\n\n"
	}
	const item = "event: response.output_item.done\ndata: " + `{"type":"response.output_item.done","output_index":0,"item":` + comp + "}\n\n"
	for _, tc := range []struct {
		name, body, want string
		second           int
	}{
		{"text", done(msg), "fine", 0},
		{"compaction in output", done(comp), "opaque-test", 0},
		{"compaction before end", item + done(""), "opaque-test", 0},
		{"truncated", end, "second", 1},
		{"malformed", end + "\n\n", "second", 1},
		{"after content", strings.ReplaceAll(item, comp, msg) + end, "response.failed", 0},
		{"named complete", strings.Replace(done(msg), `"type":"response.completed",`, "", 1), "fine", 0},
		{"header only", "event: response.completed\n", "second", 1},
		{"empty", done(""), "second", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			routes.Forget()
			a := &scripted{replies: []reply{{200, "text/event-stream", intro + tc.body}}}
			b := &scripted{replies: []reply{{200, "text/event-stream", intro + done(strings.ReplaceAll(msg, "fine", "second"))}}}
			scriptedOn(t, "a", provider.Responses, a)
			scriptedOn(t, "b", provider.Responses, b)
			orderedTestGroup(t, "m", "a/m", "b/m")
			status, out := postTo(t, New(), "/v1/responses", `{"model":"auto/m","stream":true,"input":"continue"}`)
			if status != 200 || a.n != 1 || b.n != tc.second || !strings.Contains(out, tc.want) || strings.Contains(out, "response.failed") != (tc.want == "response.failed") {
				t.Errorf("status %d, calls %d/%d, want 1/%d and %q, got %s", status, a.n, b.n, tc.second, tc.want, out)
			}
		})
	}
}
