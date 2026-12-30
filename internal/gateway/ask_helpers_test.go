package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func postOK(t *testing.T, s *Server, session, body string) (string, Route) {
	t.Helper()
	code, out := postAs(t, s, session, body)
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	return out, lastRoute(s)
}

// ccSummary is the user message Claude Code (2.1.316) puts in place of a
// conversation it compacted, the most recent messages kept after it.
const ccSummary = "This session is being continued from a previous conversation that ran out of context. The summary below covers the earlier portion of the conversation.\n\nSummary:\n1. Primary Request and Intent:\n   The parser deadlocks under load; find out why.\n\n" +
	"Continue the conversation from where it left off without asking the user any further questions. Resume directly — do not acknowledge the summary, do not recap what was happening, do not preface with \"I'll continue\" or similar. Pick up the last task as if the break never happened.\n\n" +
	"The messages after this summary are the most recent messages from before compaction, kept verbatim. The summary was written without seeing them, so something it says has not happened yet may already have happened in them."

// ccMessages posts Claude Code's Messages request, its messages given, in
// the session named.
func ccMessages(t *testing.T, s *Server, session, messages string) (string, Route) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"group/r","max_tokens":64,"messages":[`+messages+`]}`))
	req.Header.Set("x-claude-code-session-id", session)
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	return rec.Body.String(), lastRoute(s)
}

func ccUser(text string) string { return `{"role":"user","content":` + quote(text) + `}` }

func ccTool(id string) string {
	return `{"role":"assistant","content":[{"type":"tool_use","id":"` + id + `","name":"Bash","input":{"command":"go test ./parser"}}]}`
}

func ccResult(id string, texts ...string) string {
	parts := []string{`{"type":"tool_result","tool_use_id":"` + id + `","content":"ok"}`}
	for _, x := range texts {
		parts = append(parts, `{"type":"text","text":`+quote(x)+`}`)
	}
	return `{"role":"user","content":[` + strings.Join(parts, ",") + `]}`
}

func join(ms ...string) string { return strings.Join(ms, ",") }
