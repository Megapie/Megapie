package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// #5181: Command Code gave only the parameter in its message. There
// was no unsupported_input_item code. The same text in a message worked.
const commandCodeInputOnly = `{"error":{"message":"Command Code: The provider rejected this request (type: invalid_request_error, param: input). (HTTP 400)","type":"invalid_request_error"}}`

// The same of an OpenAI model it serves (xgelila on #5181, gpt-6-luna).
const commandCodeInputValue = `{"error":{"message":"Command Code: The provider rejected this request (code: invalid_value, param: input). (HTTP 400)","type":"invalid_request_error","param":"input","code":"invalid_value"}}`

func TestCodexCompactCommandCodeInput(t *testing.T) {
	const user = `{"type":"message","role":"user","content":"Two red apples."},`
	const agent = `{"type":"agent_message","author":"/root","recipient":"/root/research","content":[{"type":"input_text","text":"Keep the count."}]},`
	const ref = `{"type":"item_reference","id":"msg_1"},`
	const patch = `{"type":"custom_tool_call","call_id":"call_1","name":"apply_patch","input":"*** Begin Patch"},{"type":"custom_tool_call_output","call_id":"call_1","output":"Success"},`
	const call = `{"type":"function_call","call_id":"call_2","name":"exec_command","arguments":"{}"},{"type":"function_call_output","call_id":"call_2","output":"two"},`
	for _, tc := range []struct {
		name, items, reply string
		status             int
	}{
		{"agent", user + agent, commandCodeInputOnly, 400},
		{"one hop", user + agent, strings.Replace(commandCodeInputOnly, " (HTTP 400)", "", 1), 400},
		{"reference with text", user + ref, commandCodeInputOnly, 400},
		{"custom tool call", user + patch, commandCodeInputOnly, 400},
		{"function call", user + call, commandCodeInputOnly, 400},
		{"value", user + agent, commandCodeInputValue, 400},
		{"another MegaPie's 502", user + agent, commandCodeInputValue, 502},
		{"an item of the input", user + agent, strings.Replace(commandCodeInputOnly, "param: input", "param: input[1].type", 1), 400},
		{"provider renamed", user + agent, strings.Replace(commandCodeInputOnly, "Command Code: ", "CC (mine): ", 1), 400},
		{"no provider named", user + agent, strings.Replace(commandCodeInputOnly, "Command Code: ", "", 1), 400},
		{"message alone", user, commandCodeInputOnly, 400},
		{"words inside a message", `{"type":"message","role":"user","content":"agent_message item_reference"},`, commandCodeInputOnly, 400},
		{"empty history after flattening", ref, commandCodeInputOnly, 400},
		{"nonempty code", user + agent, strings.Replace(commandCodeInputOnly, `"type":"invalid_request_error"`, `"type":"invalid_request_error","code":"invalid_image"`, 1), 400},
		{"image in a message", user + agent, strings.Replace(commandCodeInputOnly, "param: input", "param: input[0].content[1].image_url", 1), 400},
		{"another parameter", user + agent, strings.Replace(commandCodeInputOnly, "param: input", "param: tools", 1), 400},
		{"another input failure", user + agent, `{"error":{"message":"Invalid input","type":"invalid_request_error","param":"input"}}`, 400},
		{"unauthorized", user + agent, commandCodeInputOnly, 401},
		{"forbidden", user + agent, commandCodeInputOnly, 403},
		{"limited", user + agent, commandCodeInputOnly, 429},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{t: t, reply: wholeSummary(provider.Responses)}
			f.refuse = func(b []byte) (int, string) {
				if !strings.Contains(string(b), "This is the conversation so far") {
					return tc.status, tc.reply
				}
				return 0, ""
			}
			setup(t, provider.Responses, f)
			body := `{"model":"fake/m1","stream":true,"store":false,"prompt_cache_key":"compact-input","input":[` + tc.items + `{"type":"compaction_trigger"}]}`
			s := New()
			for i := range 4 {
				rec := codexPostTo(s, body)
				if rec.Code != tc.status || rec.Body.String() != tc.reply || f.calls != i+1 || strings.Contains(string(f.got), "This is the conversation so far") {
					t.Fatalf("turn %d: %d %s after %d calls", i+1, rec.Code, rec.Body, f.calls)
				}
				if strings.Contains(tc.items, agent) && !strings.Contains(string(f.got), "Keep the count.") {
					t.Fatalf("lost the task: %s", f.got)
				}
			}
		})
	}
}

func TestCommandCodeSubagentRefusalReachesEachTurn(t *testing.T) {
	const agent = `{"type":"agent_message","author":"/root","recipient":"/root/research","content":[{"type":"input_text","text":"Count the red apples."}]}`
	const user = `{"type":"message","role":"user","content":[{"type":"input_text","text":"Count the red apples."}]}`
	for _, tc := range []struct {
		name, items, reply string
	}{
		{"subagent", agent, commandCodeInputOnly},
		{"subagent of an OpenAI model", agent, commandCodeInputValue},
		{"no agent_message", user, commandCodeInputOnly},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			var asked [][]byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				asked = append(asked, b)
				if tc.items == user || !commandCodeTakes(t, b) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(400)
					io.WriteString(w, tc.reply)
					return
				}
				answerOK(w, r, true)
			}))
			t.Cleanup(srv.Close)
			if err := provider.Save(provider.Provider{ID: "cc", Name: "Command Code", Key: "k", Models: []string{"m"}, Responses: srv.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
			s := New()
			for i := range 2 {
				want := i + 1
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"cc/m","stream":true,"store":false,"input":[`+tc.items+`]}`)))
				if rec.Code != 400 || rec.Body.String() != tc.reply {
					t.Fatalf("turn %d: %d %s", i+1, rec.Code, rec.Body)
				}
				if len(asked) != want {
					t.Fatalf("turn %d: asked %d times in all, want %d", i+1, len(asked), want)
				}
				if last := string(asked[want-1]); !strings.Contains(last, "Count the red apples.") {
					t.Errorf("turn %d went without the task: %s", i+1, last)
				}
			}
		})
	}
}
