package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// issueDSML is #1845's reply: DeepSeek's DSML for a call of the request's
// Bash tool, as cline-pass/deepseek-v4.1-flash wrote it into the content
// of a reply asked for whole. The issue shows its brackets full-width
// (＜｜DSML｜tool_calls＞) to keep them from rendering; the same request
// streamed was rescued, so the bytes had DeepSeek's own <｜DSML｜.
const issueDSML = "<｜DSML｜tool_calls>\n<｜DSML｜invoke name=\"Bash\">\n<｜DSML｜parameter name=\"command\" string=\"true\">ls /tmp</｜DSML｜parameter>\n</｜DSML｜invoke>\n</｜DSML｜tool_calls>"

const issueTools = `"tools":[{"type":"function","function":{"name":"Bash","parameters":{"type":"object","properties":{"command":{"type":"string"}},"required":["command"]}}}]`

// wholeChatUp is a chat.completion whose message says content.
func wholeChatUp(content string) string {
	c, _ := json.Marshal(content)
	return `{"id":"c1","object":"chat.completion","created":1791370000,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":` + string(c) + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`
}

type wholeCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// wholeChat sends a Chat client's request for one body (body) through
// the gateway to an upstream that answers up whole under ctype, and gives
// back the message's content (nil for null), its calls, the finish reason
// and the bytes the client read.
func wholeChat(t *testing.T, body, ctype, up string) (text *string, calls []wholeCall, finish, raw string) {
	t.Helper()
	fresh(t)
	scriptedOn(t, "a", provider.Chat, &scripted{replies: []reply{{200, ctype, up}}})
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)))
	raw = rec.Body.String()
	var got struct {
		Choices []struct {
			Message struct {
				Content   *string     `json:"content"`
				ToolCalls []wholeCall `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Choices) != 1 {
		t.Fatalf("%d %s", rec.Code, raw)
	}
	m := got.Choices[0].Message
	return m.Content, m.ToolCalls, got.Choices[0].FinishReason, raw
}
