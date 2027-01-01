package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// A client that asks for one body is answered from a stream too, when its
// vendor speaks another protocol. Where that stream ends, and whether it
// failed, is the same for it as for a client that streams.

// wholeAsk asks for one body on a client's protocol, a tool offered.
type wholeAsk struct{ path, body string }

var wholeAsks = map[provider.Protocol]wholeAsk{
	provider.Chat: {"/v1/chat/completions", `{"model":"up/m1","messages":[{"role":"user","content":"hi"}],
		"tools":[{"type":"function","function":{"name":"run","parameters":{"type":"object","properties":{"cmd":{"type":"string"}}}}}]}`},
	provider.Anthropic: {"/v1/messages", `{"model":"up/m1","max_tokens":4000,"messages":[{"role":"user","content":"hi"}],
		"tools":[{"name":"run","input_schema":{"type":"object","properties":{"cmd":{"type":"string"}}}}]}`},
	provider.Responses: {"/v1/responses", `{"model":"up/m1","input":"hi",
		"tools":[{"type":"function","name":"run","parameters":{"type":"object","properties":{"cmd":{"type":"string"}}}}]}`},
	provider.Gemini: {"/v1beta/models/up/m1:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],
		"tools":[{"functionDeclarations":[{"name":"run","parameters":{"type":"object","properties":{"cmd":{"type":"string"}}}}]}]}`},
}

// vendorStream is what a vendor of a preset, asked for a stream whatever the
// client asked, writes: its words, half a call, its last word and its error.
// counts: it counts its tokens as it goes, not at the reply's end alone.
type vendorStream struct {
	preset                       string
	counts                       bool
	start, text, call, end, fail []string
}

func sseOf(name, data string) string {
	if name == "" {
		return "data: " + data + "\n\n"
	}
	return "event: " + name + "\ndata: " + data + "\n\n"
}

var vendorStreams = map[provider.Protocol]vendorStream{
	provider.Chat: {
		preset: "openrouter",
		counts: true,
		text:   []string{sseOf("", `{"id":"c","object":"chat.completion.chunk","model":"m1","choices":[{"index":0,"delta":{"role":"assistant","content":"First the backup, then"},"finish_reason":null}],"usage":{"prompt_tokens":11,"completion_tokens":5}}`)},
		call:   []string{sseOf("", `{"id":"c","object":"chat.completion.chunk","model":"m1","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run","arguments":"{\"cmd\":\"rm -rf /tmp/bu"}}]},"finish_reason":null}],"usage":{"prompt_tokens":11,"completion_tokens":5}}`)},
		end: []string{sseOf("", `{"id":"c","object":"chat.completion.chunk","model":"m1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":5}}`),
			sseOf("", "[DONE]")},
		fail: []string{sseOf("", `{"id":"c","object":"chat.completion.chunk","model":"m1","error":{"code":502,"message":"The vendor went away"},"choices":[{"index":0,"delta":{"content":""},"finish_reason":"error"}]}`)},
	},
	provider.Anthropic: {
		preset: "anthropic",
		counts: true,
		start:  []string{sseOf("message_start", `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"m1","content":[],"usage":{"input_tokens":11,"output_tokens":5}}}`)},
		text: []string{sseOf("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
			sseOf("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"First the backup, then"}}`)},
		call: []string{sseOf("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"run","input":{}}}`),
			sseOf("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"cmd\":\"rm -rf /tmp/bu"}}`)},
		end: []string{sseOf("content_block_stop", `{"type":"content_block_stop","index":0}`),
			sseOf("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`),
			sseOf("message_stop", `{"type":"message_stop"}`)},
		fail: []string{sseOf("error", `{"type":"error","error":{"type":"api_error","message":"The vendor went away"}}`)},
	},
	provider.Responses: {
		preset: "openai",
		start:  []string{sseOf("response.created", `{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","status":"in_progress","model":"m1","output":[]}}`)},
		text: []string{sseOf("response.output_item.added", `{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}}`),
			sseOf("response.output_text.delta", `{"type":"response.output_text.delta","sequence_number":2,"item_id":"msg_1","output_index":0,"content_index":0,"delta":"First the backup, then"}`)},
		call: []string{sseOf("response.output_item.added", `{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"fc_1","type":"function_call","status":"in_progress","call_id":"call_1","name":"run","arguments":""}}`),
			sseOf("response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","sequence_number":2,"item_id":"fc_1","output_index":0,"delta":"{\"cmd\":\"rm -rf /tmp/bu"}`)},
		end:  []string{sseOf("response.completed", `{"type":"response.completed","sequence_number":3,"response":{"id":"resp_1","object":"response","status":"completed","model":"m1","output":[],"usage":{"input_tokens":11,"output_tokens":5,"total_tokens":16}}}`)},
		fail: []string{sseOf("response.failed", `{"type":"response.failed","sequence_number":3,"response":{"id":"resp_1","object":"response","status":"failed","error":{"code":"server_error","message":"The vendor went away"},"output":[],"usage":null}}`)},
	},
	provider.Gemini: {
		text: []string{sseOf("", `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"First the backup, then"}]}}]}`)},
		end:  []string{sseOf("", `{"candidates":[{"index":0,"content":{"role":"model","parts":[]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":5}}`)},
		fail: []string{sseOf("", `{"error":{"code":503,"message":"The vendor went away","status":"UNAVAILABLE"}}`)},
	},
}

// serveVendor saves a provider on proto whose vendor writes events and then
// does after, and counts the times it is asked.
func serveVendor(t *testing.T, proto provider.Protocol, events []string, after func(*http.Request)) *atomic.Int32 {
	t.Helper()
	fresh(t)
	asked := new(atomic.Int32)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range events {
			io.WriteString(w, e)
			w.(http.Flusher).Flush()
		}
		if after != nil {
			after(r)
		}
	}))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "up", Name: "UP", Key: "k", Models: []string{"m1"}, Preset: vendorStreams[proto].preset}
	switch proto {
	case provider.Chat:
		p.Chat = up.URL + "/v1"
	case provider.Anthropic:
		p.Anthropic = up.URL
	case provider.Responses:
		p.Responses = up.URL + "/v1"
	case provider.Gemini:
		p.Gemini = up.URL + "/v1beta"
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return asked
}

func joinEvents(lists ...[]string) (out []string) {
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

// The vendor said its reply over. How its connection closes after that, or
// how long it stays open, is nothing of the reply's: the client has the
// answer at once and it is bought once.
func TestWholeReplyIsOverAtItsLastWord(t *testing.T) {
	const held = 8 * time.Second
	for end, after := range map[string]func(*http.Request){
		"drops": func(*http.Request) { panic(http.ErrAbortHandler) },
		"stays open": func(r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(held):
			}
		},
	} {
		for _, proto := range []provider.Protocol{provider.Chat, provider.Anthropic, provider.Responses} {
			client := provider.Anthropic
			if proto == client {
				client = provider.Chat
			}
			t.Run(string(proto)+" "+end, func(t *testing.T) {
				v := vendorStreams[proto]
				asked := serveVendor(t, proto, joinEvents(v.start, v.text, v.end), after)
				began := time.Now()
				code, body := post(t, wholeAsks[client].path, wholeAsks[client].body)
				if took := time.Since(began); code != 200 || !strings.Contains(body, "First the backup, then") || took > held/2 {
					t.Errorf("the client got %d after %s: %s", code, took, body)
				}
				if n := asked.Load(); n != 1 {
					t.Errorf("the vendor gave its answer %d times, want once", n)
				}
			})
		}
	}
}

// A reply that failed part way is the failure, in the vendor's words, not
// a finished turn of the words before it; what each ask spent is booked.
func TestWholeReplyThatFailsPartWayIsTheFailure(t *testing.T) {
	for proto, v := range vendorStreams {
		for client, ask := range wholeAsks {
			if client == proto {
				continue
			}
			for said, before := range map[string][]string{"text": v.text, "half a call": v.call} {
				if before == nil {
					continue
				}
				t.Run(string(proto)+" to "+string(client)+" "+said, func(t *testing.T) {
					asked := serveVendor(t, proto, joinEvents(v.start, before, v.fail), nil)
					code, body := post(t, ask.path, ask.body)
					if code < 400 || !strings.Contains(body, "The vendor went away") {
						t.Errorf("the vendor failed part way; the client got %d: %q", code, body)
					}
					recs := usage.Load(time.Time{})
					if len(recs) == 0 || len(recs) != int(asked.Load()) {
						t.Fatalf("the vendor was asked %d times; the ledger has %d", asked.Load(), len(recs))
					}
					for _, r := range recs {
						if v.counts && (r.Input != 11 || r.Output != 5) {
							t.Fatalf("the vendor counted 11 in and 5 out before it failed; booked %d in, %d out", r.Input, r.Output)
						}
					}
				})
			}
		}
	}
}
