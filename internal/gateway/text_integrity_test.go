package gateway

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

const toolSyntax = `<tool_call>{"name":"lookup_color","arguments":{"sample":"sky"}}</tool_call>`

func TestToolSyntaxRemainsChatText(t *testing.T) {
	const opt = `,"tools":[{"type":"function","function":{"name":"lookup_color","parameters":{"type":"object","properties":{"sample":{"type":"string"}}}}}]`
	for _, mode := range []struct{ name, fields string }{{"not-offered", ""}, {"offered", opt}, {"none", opt + `,"tool_choice":"none"`}} {
		t.Run(mode.name, func(t *testing.T) {
			base := `{"model":"a/m","messages":[{"role":"user","content":"What color is the sky?"}]` + mode.fields
			want := toolSyntax
			text, calls, finish, _ := relayedChat(t, base+`,"stream":true}`, chunkOf(want[:5]), chunkOf(want[5:]), stopChunk)
			if len(calls) != 0 || text != want || finish != "stop" {
				t.Errorf("stream returned %q, calls %v, finish %s", text, calls, finish)
			}
			content, whole, stop, _ := wholeChat(t, base+"}", "application/json", wholeChatUp(want))
			if len(whole) != 0 || content == nil || *content != want || stop != "stop" {
				t.Errorf("whole reply lost text or added a call, calls %v, finish %s", whole, stop)
			}
		})
	}
}

func TestNativeToolKeepsItsCallID(t *testing.T) {
	const body = `{"model":"a/m","messages":[{"role":"user","content":"Color?"}],"tools":[{"type":"function","function":{"name":"lookup_color","parameters":{"type":"object"}}}]}`
	const wire = `{"id":"reply","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"actual_id","type":"function","function":{"name":"lookup_color","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`
	_, calls, finish, _ := wholeChat(t, body, "application/json", wire)
	if len(calls) != 1 || calls[0].ID != "actual_id" || calls[0].Function.Name != "lookup_color" || finish != "tool_calls" {
		t.Fatal("native call not forwarded")
	}

}
func TestToolSyntaxRemainsTextAcrossAPIs(t *testing.T) {
	const mock = toolSyntax
	const rsp = `{"model":"a/m","stream":%v,"store":false,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Color?"}]}],"tools":[{"type":"function","name":"lookup_color","parameters":{"type":"object"}}],"tool_choice":"none"}`
	const ant = `{"model":"a/m","stream":true,"max_tokens":100,"messages":[{"role":"user","content":"Color?"}],"tools":[{"name":"lookup_color","input_schema":{"type":"object"}}],"tool_choice":{"type":"none"}}`
	const gem = `{"contents":[{"role":"user","parts":[{"text":"Color?"}]}],"tools":[{"functionDeclarations":[{"name":"lookup_color","parameters":{"type":"object"}}]}],"toolConfig":{"functionCallingConfig":{"mode":"NONE"}}}`
	txt, _ := json.Marshal(mock)
	whole := fmt.Sprintf(`{"id":"r1","object":"response","model":"m","status":"completed","output":[{"type":"message","role":"assistant","id":"msg_1","status":"completed","content":[{"type":"output_text","text":%s}]}]}`, txt)
	for _, c := range []struct {
		name, path, ask, answer string
		proto                   provider.Protocol
	}{
		{"responsesSSE", "/v1/responses", fmt.Sprintf(rsp, true), responsesSSE(mock), provider.Responses},
		{"responsesWhole", "/v1/responses", fmt.Sprintf(rsp, false), whole, provider.Responses},
		{"anthropicSSE", "/v1/messages", ant, anthropicSSE(mock), provider.Anthropic},
		{"geminiSSE", "/v1beta/models/a/m:streamGenerateContent?alt=sse", gem, geminiSSE(mock), provider.Gemini},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh(t)
			ct := "text/event-stream"
			if c.name == "responsesWhole" {
				ct = "application/json"
			}
			up := &scripted{replies: []reply{{200, ct, c.answer}}}
			if c.proto == provider.Gemini {
				u := httptest.NewServer(up)
				t.Cleanup(u.Close)
				if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Gemini: u.URL + "/v1beta"}); err != nil {
					t.Fatal(err)
				}
			} else {
				scriptedOn(t, "a", c.proto, up)
			}
			res := httptest.NewRecorder()
			New().Handler().ServeHTTP(res, httptest.NewRequest("POST", c.path, strings.NewReader(c.ask)))
			if res.Code != 200 || up.n != 1 {
				t.Fatalf("status=%d upstream=%d", res.Code, up.n)
			}
			b := res.Body.Bytes()
			var text string
			var calls []string
			switch c.name {
			case "responsesSSE":
				text, calls, _, _, _ = responsesStreamRead(t, string(b))
			case "responsesWhole":
				var doc struct {
					Output []struct {
						Type, Name string
						Content    []struct{ Text string }
					}
				}
				if err := json.Unmarshal(b, &doc); err != nil {
					t.Fatal(err)
				}
				for _, item := range doc.Output {
					if item.Type == "function_call" {
						calls = append(calls, item.Name)
					}
					for _, part := range item.Content {
						text += part.Text
					}
				}
			case "anthropicSSE":
				text, calls, _, _ = anthropicRead(t, string(b))
			case "geminiSSE":
				text, calls, _ = geminiRead(t, string(b))
			}

			if text != mock || len(calls) != 0 {
				t.Errorf("text %q, calls %q", text, calls)
			}
		})
	}
}
