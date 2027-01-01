package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// countingVendor is a Chat vendor that answers every request with a word,
// streamed or whole as asked, and counts the requests it got, keeping
// the last one's body.
type countingVendor struct {
	asked atomic.Int64
	last  atomic.Pointer[string]
}

func (v *countingVendor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	got := string(body)
	v.last.Store(&got)
	v.asked.Add(1)
	if strings.Contains(string(body), `"stream":true`) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4-pro","choices":[{"index":0,"delta":{"role":"assistant","content":"read it"}}]}`+"\n\n")
		io.WriteString(w, `data: {"id":"c1","object":"chat.completion.chunk","model":"deepseek-v4-pro","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"deepseek-v4-pro","choices":[{"index":0,"message":{"role":"assistant","content":"read it"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`)
}

// repeatedToolGateway is a gateway whose provider wb serves deepseek-v4-pro from v.
func repeatedToolGateway(t *testing.T, v *countingVendor) string {
	t.Helper()
	fresh(t)
	vendor := httptest.NewServer(v)
	t.Cleanup(vendor.Close)
	if err := provider.Save(provider.Provider{ID: "wb", Name: "WorkBuddy", Key: "k", Chat: vendor.URL + "/v1", Models: []string{"deepseek-v4-pro"}}); err != nil {
		t.Fatal(err)
	}
	gw := httptest.NewServer(New().Handler())
	t.Cleanup(gw.Close)
	return gw.URL
}

// codexRead is the reporter's turn: Codex Desktop's exec_command reading
// the same code, its output's wall time and chunk id differing each run.
func codexRead(i int) (args, result string) {
	return `{"cmd":"sed -n 1,200p src/parser.rs","workdir":"/Users/audie/code/app"}`,
		fmt.Sprintf("Chunk ID: %06x\nWall time: 0.0%d1 seconds\nProcess exited with code 0\nOriginal token count: 41\nOutput:\npub fn parse(s: &str) -> Ast {\n    todo!()\n}\n", 0xa1b2c3+i, i%9)
}

func toolTurns(from provider.Protocol, n int, stream bool) string {
	var items []string
	switch from {
	case provider.Responses:
		items = append(items, `{"type":"message","role":"user","content":[{"type":"input_text","text":"why does parse panic?"}]}`)
		for i := range n {
			args, result := codexRead(i)
			items = append(items,
				fmt.Sprintf(`{"type":"reasoning","summary":[{"type":"summary_text","text":"Reading parser %d"}]}`, i),
				fmt.Sprintf(`{"type":"function_call","name":"exec_command","arguments":%q,"call_id":"call_%d"}`, args, i),
				fmt.Sprintf(`{"type":"function_call_output","call_id":"call_%d","output":%q}`, i, result))
		}

		return fmt.Sprintf(`{"model":"wb/deepseek-v4-pro","stream":%t,"store":false,"instructions":"You are Codex.","tools":[{"type":"function","name":"exec_command","parameters":{"type":"object","properties":{"cmd":{"type":"string"}}}}],"input":[%s]}`, stream, strings.Join(items, ","))
	case provider.Chat:
		items = append(items, `{"role":"user","content":"why does parse panic?"}`)
		for i := range n {
			args, result := codexRead(i)
			items = append(items,
				fmt.Sprintf(`{"role":"assistant","content":null,"tool_calls":[{"id":"call_%d","type":"function","function":{"name":"exec_command","arguments":%q}}]}`, i, args),
				fmt.Sprintf(`{"role":"tool","tool_call_id":"call_%d","content":%q}`, i, result))
		}

		return fmt.Sprintf(`{"model":"wb/deepseek-v4-pro","stream":%t,"tools":[{"type":"function","function":{"name":"exec_command","parameters":{"type":"object"}}}],"messages":[%s]}`, stream, strings.Join(items, ","))
	case provider.Anthropic:
		items = append(items, `{"role":"user","content":"why does parse panic?"}`)
		for i := range n {
			args, result := codexRead(i)
			items = append(items,
				fmt.Sprintf(`{"role":"assistant","content":[{"type":"text","text":"Let me look again."},{"type":"tool_use","id":"toolu_%d","name":"Bash","input":%s}]}`, i, args),
				fmt.Sprintf(`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_%d","content":%q}]}`, i, result))
		}

		return fmt.Sprintf(`{"model":"wb/deepseek-v4-pro","max_tokens":8000,"stream":%t,"tools":[{"name":"Bash","input_schema":{"type":"object"}}],"messages":[%s]}`, stream, strings.Join(items, ","))
	}
	// Gemini
	items = append(items, `{"role":"user","parts":[{"text":"why does parse panic?"}]}`)
	for i := range n {
		args, result := codexRead(i)
		items = append(items,
			fmt.Sprintf(`{"role":"model","parts":[{"functionCall":{"name":"run_shell_command","args":%s}}]}`, args),
			fmt.Sprintf(`{"role":"user","parts":[{"functionResponse":{"name":"run_shell_command","response":{"output":%q}}}]}`, result))
	}

	return fmt.Sprintf(`{"tools":[{"functionDeclarations":[{"name":"run_shell_command","parameters":{"type":"object"}}]}],"contents":[%s]}`, strings.Join(items, ","))
}

var toolAPIs = []struct {
	name   string
	from   provider.Protocol
	path   string
	stream bool
	done   string // how the agent's reply ends well
}{
	{"responses", provider.Responses, "/v1/responses", true, `"type":"response.completed"`},
	{"responses whole", provider.Responses, "/v1/responses", false, `"status":"completed"`},
	{"codex", provider.Responses, CodexPath + "/responses", true, `"type":"response.completed"`},
	{"chat", provider.Chat, "/v1/chat/completions", true, "data: [DONE]"},
	{"chat whole", provider.Chat, "/v1/chat/completions", false, `"finish_reason":"stop"`},
	{"anthropic", provider.Anthropic, "/v1/messages", true, `"type":"message_stop"`},
	{"anthropic whole", provider.Anthropic, "/v1/messages", false, `"stop_reason":"end_turn"`},
	{"gemini", provider.Gemini, "/v1beta/models/wb/deepseek-v4-pro:streamGenerateContent?alt=sse", true, `"finishReason":"STOP"`},
}

func askAgent(t *testing.T, url, body string) string {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("session_id", "01a15199-593c-77d1-9913-ce0e1efd48e8")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 {
		t.Fatalf("status %d: %s", res.StatusCode, b)
	}
	return string(b)
}

// lastOf is the last item of body's list at key.
func lastOf(body, key string) gjson.Result {
	var last gjson.Result
	getIn([]byte(body), key).ForEach(func(_, v gjson.Result) bool {
		last = v
		return true
	})
	return last
}

func TestRepeatedToolResultsReachTheModel(t *testing.T) {
	for _, api := range toolAPIs {
		t.Run(api.name, func(t *testing.T) {
			v := &countingVendor{}
			gw := repeatedToolGateway(t, v)
			for i, turns := range []int{8, 9} {
				got := askAgent(t, gw+api.path, toolTurns(api.from, turns, api.stream))
				if n := v.asked.Load(); n != int64(i+1) || !strings.Contains(got, "read it") || !strings.Contains(got, api.done) {
					t.Errorf("%d turns: vendor calls %d, reply %s", turns, n, got)
					continue
				}
				last := lastOf(*v.last.Load(), "messages")
				_, want := codexRead(turns - 1)
				if last.Get("role").String() != "tool" || last.Get("content").String() != want {
					t.Errorf("%d turns: last tool result changed: %s", turns, last.Raw)
				}
			}
		})
	}
}

func TestRepeatedToolsOnCodexOwnSignIn(t *testing.T) {
	fresh(t)
	v := &countingVendor{}
	up := httptest.NewServer(v)
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	gw := httptest.NewServer(New().Handler())
	t.Cleanup(gw.Close)
	for i, turns := range []int{8, 9} {
		body := strings.Replace(toolTurns(provider.Responses, turns, true), `"model":"wb/deepseek-v4-pro"`, `"model":"gpt-5.5"`, 1)
		askAgent(t, gw.URL+CodexPath+"/responses", body)
		if n := v.asked.Load(); n != int64(i+1) {
			t.Errorf("%d turns: backend requests %d", turns, n)
			continue
		}
		_, want := codexRead(turns - 1)
		if out := lastOf(*v.last.Load(), "input").Get("output").String(); out != want {
			t.Errorf("%d turns: tool result changed: %q", turns, out)
		}
	}
}

// deepseekLoop is the reporter's reasoning, line for line as dsh showed it
// under 思考 (#1359, Moody-Sin): DeepSeek Max's last lines, each its own
// paragraph, a round of seven changing a word or two from one to the next.
var deepseekLoop = []string{
	"Now.", "Writing.", "Go.", "Let me write.", "OK.", "Here.", "Produce.",
	"Now.", "Writing.", "Final.", "Go.", "Let me write.", "OK.", "Producing.",
	"Now.", "Writing.", "Go.", "Let me write.", "OK.", "Here.", "Produce.",
	"Now.", "Writing.", "Final.", "Go.", "Let me write.", "OK.", "Producing.",
}

func chatEvent(field, s string) string {
	b, _ := json.Marshal(map[string]any{"id": "c1", "object": "chat.completion.chunk", "model": "deepseek-v4-max",
		"choices": []map[string]any{{"index": 0, "delta": map[string]any{field: s}}}})
	return "data: " + string(b) + "\n\n"
}

var streamAPIs = []struct {
	name, path, body            string
	done, failed, delta, output string
}{
	{"chat", "/v1/chat/completions", `{"model":"ds/deepseek-v4-max","stream":true,"messages":[{"role":"user","content":"add TOML"}]}`,
		"data: [DONE]", `data: {"error":{"message":"`, "choices.0.delta.content", "usage.completion_tokens"},
	{"anthropic", "/v1/messages", `{"model":"ds/deepseek-v4-max","max_tokens":32000,"stream":true,"messages":[{"role":"user","content":"add TOML"}]}`,
		`"type":"message_stop"`, "event: error\ndata: {\"error\":{", "delta.text", "usage.output_tokens"},
	{"responses", "/v1/responses", `{"model":"ds/deepseek-v4-max","stream":true,"input":"add TOML"}`,
		`"type":"response.completed"`, `"type":"response.failed"`, "delta", "response.usage.output_tokens"},
	{"gemini", "/v1beta/models/ds/deepseek-v4-max:streamGenerateContent?alt=sse", `{"contents":[{"role":"user","parts":[{"text":"add TOML"}]}]}`,
		`"finishReason":"STOP"`, `"status":"UNAVAILABLE"`, "candidates.0.content.parts.0.text", "usageMetadata.candidatesTokenCount"},
}

func TestRepeatedStreamReachesItsEnd(t *testing.T) {
	for _, api := range streamAPIs {
		t.Run(api.name, func(t *testing.T) {
			fresh(t)
			var calls atomic.Int64
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "text/event-stream")
				for i := range 1200 {
					io.WriteString(w, chatEvent("reasoning_content", deepseekLoop[i%len(deepseekLoop)]+"\n\n"))
				}
				for range 600 {
					io.WriteString(w, chatEvent("content", "Reading again.\n"))
				}
				io.WriteString(w, chatEvent("content", "Done: parse() now takes .toml."))
				io.WriteString(w, `data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":40,"completion_tokens":900,"total_tokens":940}}`+"\n\ndata: [DONE]\n\n")
			}))
			t.Cleanup(up.Close)
			if err := provider.Save(provider.Provider{ID: "ds", Chat: up.URL + "/v1", Name: "DeepSeek", Key: "k", Models: []string{"deepseek-v4-max"}}); err != nil {
				t.Fatal(err)
			}
			gw := httptest.NewServer(New().Handler())
			t.Cleanup(gw.Close)
			got := askAgent(t, gw.URL+api.path, api.body)
			lines, tokens := 0, int64(0)
			err := readSSE(strings.NewReader(got), func(event, data string) error {
				if n := gjson.Get(data, api.output); n.Exists() {
					tokens = n.Int()
				}
				if api.name != "responses" || event == "response.output_text.delta" {
					lines += strings.Count(gjson.Get(data, api.delta).String(), "Reading again.")
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if n := calls.Load(); n != 1 || lines != 600 || tokens != 900 || !strings.Contains(got, "parse() now takes") || !strings.Contains(got, api.done) || strings.Contains(got, api.failed) {
				t.Errorf("%d calls, %d lines, %d output tokens, end %q", n, lines, tokens, got[max(0, len(got)-400):])
			}
		})
	}
}
