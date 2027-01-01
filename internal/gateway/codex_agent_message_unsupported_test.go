package gateway

import (
	"strings"
	"testing"
)

func TestRefusedInputIsDeliveredOnce(t *testing.T) {
	for _, tc := range []struct{ kind, item, reason string }{
		{"agent_message", `{"type":"agent_message","author":"/root","content":[{"type":"input_text","text":"Message Type: NEW_TASK\nTask name: /root/helper\nPayload: hello"}]}`, "Unsupported input item: agent_message"},
		{"compaction", `{"type":"compaction","id":"cmp_a","encrypted_content":"sealed"}`, "The encrypted content for item cmp_a could not be verified"},
		{"reasoning", `{"type":"reasoning","id":"rs_a","encrypted_content":"sealed"}`, "The encrypted content for item rs_a could not be verified"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			fresh(t)
			u := &relayUpstream{status: 400, errMsg: `{"error":{"message":"` + tc.reason + `","type":"invalid_request_error","param":"input"}}`}
			saveRelay(t, u)
			rec := codexPostTo(New(), `{"model":"relay/gpt-5.4","input":[`+tc.item+`,{"type":"message","role":"user","content":"continue"}]}`)
			sent := u.asked()
			if rec.Code != 400 || !strings.Contains(rec.Body.String(), tc.reason) || len(sent) != 1 || len(sent[0]) != 2 || sent[0][0]["type"] != tc.kind {
				t.Fatalf("got %d %s, upstream inputs %v", rec.Code, rec.Body.String(), sent)
			}
		})
	}
}
