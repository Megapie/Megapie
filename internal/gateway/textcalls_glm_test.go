package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// responsesItems sends body to the gateway's Responses endpoint, upstream
// answering up, and gives back the output items the client read.
func responsesItems(t *testing.T, body string, up ...string) (items []map[string]any, raw string) {
	t.Helper()
	fresh(t)
	a := &scripted{replies: []reply{{200, "text/event-stream", sse(append(up, `data: [DONE]`)...)}}}
	scriptedOn(t, "a", provider.Chat, a)
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	raw = rec.Body.String()
	if strings.Contains(body, `"stream":true`) {
		for _, line := range strings.Split(raw, "\n") {
			data, ok := strings.CutPrefix(line, "data: ")
			if !ok {
				continue
			}
			var ev struct {
				Type string         `json:"type"`
				Item map[string]any `json:"item"`
			}
			if json.Unmarshal([]byte(data), &ev) == nil && ev.Type == "response.output_item.done" {
				items = append(items, ev.Item)
			}
		}
		return items, raw
	}
	var r struct {
		Output []map[string]any `json:"output"`
	}
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatalf("unreadable reply: %v\n%s", err, raw)
	}
	return r.Output, raw
}

// A GLM block naming a tool the request didn't offer stays the text it was.
func TestGLMTextCallUnofferedLeftAsText(t *testing.T) {
	block := "<tool_call>rm_rf<arg_key>path</arg_key><arg_value>/</arg_value></tool_call>"
	text, calls, finish, _ := relayedChat(t, `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}],`+textCallTools+`}`,
		chunkOf("Like this: "+block), stopChunk)
	if text != "Like this: "+block || len(calls) != 0 || finish != "stop" {
		t.Fatalf("text %q calls %v finish %q", text, calls, finish)
	}
	items, raw := responsesItems(t, `{"model":"a/m","stream":true,"input":"go","tools":[{"type":"custom","name":"exec"}]}`,
		chunkOf(block), stopChunk)
	for _, it := range items {
		if it["type"] != "message" {
			t.Fatalf("item %v\n%s", it, raw)
		}
	}
	if !strings.Contains(raw, "rm_rf") {
		t.Fatalf("text lost: %s", raw)
	}
}
