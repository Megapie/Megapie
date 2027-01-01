package gateway

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// streamedAsk is a client's ask for one body, asked as a stream.
func streamedAsk(client provider.Protocol) wholeAsk {
	a := wholeAsks[client]
	if client == provider.Gemini {
		return wholeAsk{strings.Replace(a.path, ":generateContent", ":streamGenerateContent?alt=sse", 1), a.body}
	}
	return wholeAsk{a.path, strings.Replace(a.body, "{", `{"stream":true,`, 1)}
}

func chatDeltaEvent(delta string) string {
	return sseOf("", `{"id":"c","object":"chat.completion.chunk","model":"m1","choices":[{"index":0,"delta":`+delta+`,"finish_reason":null}]}`)
}

// finishedTurn is what tells each client that its turn ended as it should.
var finishedTurn = map[provider.Protocol][]string{
	provider.Chat:      {`"finish_reason":"stop"`, `"finish_reason":"tool_calls"`, "[DONE]"},
	provider.Anthropic: {"message_stop", `"stop_reason":"tool_use"`, `"stop_reason":"end_turn"`},
	provider.Responses: {"response.completed"},
	provider.Gemini:    {`"finishReason"`},
}

// Many Chat vendors end a whole reply saying nothing of its end, so one that
// just stops is taken as whole. One that stops inside a call's arguments
// can't be: the client is told it was cut, by whichever protocol it speaks,
// whether the vendor's relay still wrote its [DONE] or not.
func TestChatReplyCutInsideACallIsCut(t *testing.T) {
	const cut = "the reply ended before it was complete"
	for end, last := range map[string][]string{"closes": nil, "says [DONE]": {sseOf("", "[DONE]")}} {
		for client := range wholeAsks {
			for _, stream := range []bool{true, false} {
				if !stream && client == provider.Chat {
					continue // relayed whole as the vendor wrote it: no stream to cut
				}
				name := string(client) + " whole, vendor " + end
				ask := wholeAsks[client]
				if stream {
					name, ask = string(client)+" streamed, vendor "+end, streamedAsk(client)
				}
				t.Run(name, func(t *testing.T) {
					serveVendor(t, provider.Chat, joinEvents([]string{
						chatDeltaEvent(`{"role":"assistant","content":"Writing it."}`),
						chatDeltaEvent(`{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run","arguments":"{\"cmd\":\"rm -rf /tmp/bu"}}]}`),
					}, last), nil)
					code, body := post(t, ask.path, ask.body)
					if !strings.Contains(body, cut) || !stream && code < 400 {
						t.Fatalf("the call was cut; the client got %d: %s", code, body)
					}
					for _, done := range finishedTurn[client] {
						if strings.Contains(body, done) {
							t.Errorf("the client is told %s of a reply that was cut: %s", done, body)
						}
					}
				})
			}
		}
	}
}

// The same vendor's reply of two calls, their pieces come by turns, whose
// arguments are whole is whole, though it says nothing of its end either.
func TestChatReplyOfWholeCallsWithNoEndIsWhole(t *testing.T) {
	for client := range wholeAsks {
		t.Run(string(client), func(t *testing.T) {
			serveVendor(t, provider.Chat, []string{
				chatDeltaEvent(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run","arguments":"{\"cmd\":\"echo "}}]}`),
				chatDeltaEvent(`{"tool_calls":[{"index":1,"id":"call_2","type":"function","function":{"name":"run","arguments":"{\"cmd\":"}}]}`),
				chatDeltaEvent(`{"tool_calls":[{"index":0,"function":{"arguments":"{\\\"\"}"}}]}`),
				chatDeltaEvent(`{"tool_calls":[{"index":1,"function":{"arguments":"\"ls\"}"}}]}`),
			}, nil)
			code, body := post(t, streamedAsk(client).path, streamedAsk(client).body)
			if code != 200 || strings.Contains(body, "ended before") || !strings.Contains(body, "call_1") && client != provider.Gemini || !strings.Contains(body, "ls") {
				t.Errorf("the client got %d: %s", code, body)
			}
		})
	}
}
