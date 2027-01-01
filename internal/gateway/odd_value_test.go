package gateway

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// A relay or a local server gives one value of its reply otherwise than the
// API it speaks: its counts with a decimal point, its id a number, a call's
// arguments as the object they say. The words, the calls and the counts that
// come with that value are the client's and the ledger's all the same.

var countGiven = regexp.MustCompile(`((?:_tokens|TokenCount)":)(\d+)`)

// oddReplies is each such reply, made of one as its API has it.
var oddReplies = map[string]func(string) string{
	"counts with a decimal point": func(s string) string { return countGiven.ReplaceAllString(s, "$1$2.0") },
	"an id that is a number": strings.NewReplacer(`"id":"c"`, `"id":7`, `"message":{"id":"msg_1"`, `"message":{"id":7`,
		`{"id":"msg_1","type":"message","role":"assistant","model"`, `{"id":7,"type":"message","role":"assistant","model"`,
		`"id":"resp_1"`, `"id":7`, `{"candidates"`, `{"responseId":7,"candidates"`).Replace,
}

func TestOddValueCostsOnlyItself(t *testing.T) {
	for odd, written := range oddReplies {
		for proto, v := range vendorStreams {
			for client := range wholeAsks {
				for _, how := range []string{"streamed", "whole"} {
					t.Run(string(proto)+" vendor, "+odd+", "+string(client)+" "+how, func(t *testing.T) {
						ask, said := wholeAsks[client], "First the backup, then"
						if how == "streamed" {
							ask = streamedAsk(client)
						}
						var asked *atomic.Int32
						if reply := wholeReplies[proto]; how == "whole" && client == proto && reply != "" {
							said = "It is forty two."
							asked = wholeVendor(t, proto, func(w http.ResponseWriter, _ int32) {
								w.Header().Set("Content-Type", "application/json")
								io.WriteString(w, written(reply))
							})
						} else {
							events := joinEvents(v.start, v.text, v.end)
							for i, e := range events {
								events[i] = written(e)
							}
							asked = serveVendor(t, proto, events, nil)
						}
						code, body := post(t, ask.path, ask.body)
						if n := asked.Load(); code != 200 || !strings.Contains(body, said) || n != 1 {
							t.Errorf("asked %d times, the client got %d: %s", n, code, body)
						}
						recs := usage.Load(time.Time{})
						if len(recs) != 1 || recs[0].Input != 11 || recs[0].Output != 5 {
							t.Errorf("the vendor counted 11 in and 5 out; booked %+v", recs)
						}
					})
				}
			}
		}
	}
}

// A Chat vendor asked for a stream may answer whole. Its reply is read the
// same way.
func TestOddValueInAReplyGivenWhole(t *testing.T) {
	for odd, written := range oddReplies {
		for _, client := range []provider.Protocol{provider.Anthropic, provider.Responses, provider.Gemini} {
			t.Run(odd+", "+string(client), func(t *testing.T) {
				asked := wholeVendor(t, provider.Chat, func(w http.ResponseWriter, _ int32) {
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, written(wholeReplies[provider.Chat]))
				})
				code, body := post(t, wholeAsks[client].path, wholeAsks[client].body)
				if n := asked.Load(); code != 200 || !strings.Contains(body, "It is forty two.") || n != 1 {
					t.Errorf("asked %d times, the client got %d: %s", n, code, body)
				}
			})
		}
	}
}

// A call's arguments are a string of JSON at OpenAI, and the JSON itself at
// some vendors: the client gets the call either way.
func TestCallArgumentsGivenAsAnObject(t *testing.T) {
	for client, at := range map[provider.Protocol]string{
		provider.Anthropic: `content.#(type=="tool_use").input.cmd`,
		provider.Gemini:    `candidates.0.content.parts.#(functionCall).functionCall.args.cmd`,
		provider.Responses: `output.#(type=="function_call").arguments`,
	} {
		for _, how := range []string{"streamed", "whole"} {
			t.Run(string(client)+" "+how, func(t *testing.T) {
				serveVendor(t, provider.Chat, []string{
					chatDeltaEvent(`{"role":"assistant","content":"Looking."}`),
					chatDeltaEvent(`{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run","arguments":{"cmd":"ls -la"}}}]}`),
					sseOf("", `{"id":"c","object":"chat.completion.chunk","model":"m1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":11,"completion_tokens":5}}`),
					sseOf("", "[DONE]"),
				}, nil)
				ask := wholeAsks[client]
				if how == "streamed" {
					ask = streamedAsk(client)
				}
				code, body := post(t, ask.path, ask.body)
				got := body
				if how == "whole" {
					got = gjson.Get(body, at).String()
				}
				if code != 200 || !strings.Contains(got, "ls -la") {
					t.Errorf("the vendor called run with ls -la; the client got %d: %s", code, body)
				}
			})
		}
	}
}

// An error said in a shape of its own is one whatever else is odd beside it.
func TestOddErrorBesideAnOddValueIsAnError(t *testing.T) {
	for client := range wholeAsks {
		t.Run(string(client), func(t *testing.T) {
			serveVendor(t, provider.Chat, []string{
				chatDeltaEvent(`{"role":"assistant","content":"Looking."}`),
				sseOf("", `{"id":7,"choices":[],"error":"the account is out of credit"}`),
			}, nil)
			_, body := post(t, streamedAsk(client).path, streamedAsk(client).body)
			if !strings.Contains(body, "the account is out of credit") {
				t.Errorf("the client got: %s", body)
			}
			for _, done := range finishedTurn[client] {
				if strings.Contains(body, done) && done != "[DONE]" {
					t.Errorf("the client is told %s of a reply that failed: %s", done, body)
				}
			}
		})
	}
}
