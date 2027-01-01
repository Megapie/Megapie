package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// commandCodeInputRefusal is Command Code's answer, byte for byte as #5181
// and #5259 quote it, to a Responses request with an input item other than
// a message, a function call, its output or reasoning.
const commandCodeInputRefusal = `{"error":{"message":"input items may be messages, function calls, function call outputs and reasoning. Item references need stored responses, which are not kept.","type":"invalid_request_error","param":"input","code":"unsupported_input_item"}}`

// compactSubagentRequest is a Codex subagent's compaction, as #5259's: its
// task and a follow-up came as agent_message items, among calls Command
// Code doesn't take either.
const compactSubagentRequest = `{"model":"fake/m1","stream":true,"store":false,"prompt_cache_key":"subagent-1","input":[
  {"type":"agent_message","author":"/root","recipient":"/root/research","content":[{"type":"input_text","text":"Message Type: NEW_TASK\nPayload:\nCompare Vault secret rotation with rollout restart timing."}]},
  {"type":"custom_tool_call","id":"ctc_1","call_id":"call_1","name":"apply_patch","input":"*** Begin Patch\n*** Add File: notes.md\n+rotation results\n*** End Patch"},
  {"type":"custom_tool_call_output","call_id":"call_1","output":"Success. Updated the following files:\nA notes.md"},
  {"type":"message","role":"assistant","content":[{"type":"output_text","text":"The rotation results are in notes.md."}]},
  {"type":"agent_message","author":"/root","recipient":"/root/research","content":[{"type":"input_text","text":"Message Type: MESSAGE\nPayload:\nKeep the observed event order in the summary."}]},
  {"type":"compaction_trigger"}]}`

// commandCodeTakes is whether Command Code's /responses takes a request's
// input as its refusal says: messages, function calls, their outputs and
// reasoning, nothing else.
func commandCodeTakes(t *testing.T, body []byte) bool {
	t.Helper()
	var q struct {
		Input []struct {
			Type string `json:"type"`
		} `json:"input"`
	}
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("summary request: %v: %s", err, body)
	}
	for _, it := range q.Input {
		switch it.Type {
		case "", "message", "function_call", "function_call_output", "reasoning":
		default:
			return false
		}
	}
	return true
}

func TestCodexCompactUnsupportedInputItemIsReturned(t *testing.T) {
	// Mistral Responses API refusal for custom_tool_call items (#10313).
	const mistralInputRefusal = `{"error":{"message":"input: Value error, Input items of type 'custom_tool_call' are not supported.","type":"invalid_request_error","code":"3051"}}`
	remote := `{"error":{"message":` + quote("Remote MegaPie: Command Code: "+commandCodeInputRefusal) + `,"type":"invalid_request_error"}}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"400", 400, commandCodeInputRefusal},
		{"Mistral 400", 400, mistralInputRefusal},
		{"another MegaPie's 400", 400, remote},
		{"another MegaPie's 502", 502, remote},
		{"stream error", 200, sse(`data: {"type":"error",` + strings.TrimPrefix(commandCodeInputRefusal, "{"))},
		{"failed response", 200, sse(`data: {"type":"response.failed","response":{"id":"r1","status":"failed",` + strings.TrimPrefix(commandCodeInputRefusal, "{") + `}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{t: t}
			f.refuse = func(b []byte) (int, string) {
				f.reply = wholeSummary(provider.Responses)
				if !commandCodeTakes(t, b) {
					if tc.status != 200 {
						return tc.status, tc.body
					}
					f.reply = tc.body
				}
				return 0, ""
			}
			setup(t, provider.Responses, f)
			s := New()
			for i := range 4 {
				rec := codexPostTo(s, compactSubagentRequest)
				if tc.status == 200 {
					if rec.Code != 502 || !strings.Contains(rec.Body.String(), "input items may be messages") {
						t.Fatalf("error event: %d %s", rec.Code, rec.Body)
					}
				} else if rec.Code != tc.status || rec.Body.String() != tc.body {
					t.Fatalf("upstream error: %d %s", rec.Code, rec.Body)
				}
				if f.calls != i+1 || commandCodeTakes(t, f.got) {
					t.Fatalf("request %d sent %d times, last %s", i+1, f.calls, f.got)
				}
			}
			for _, want := range []string{"Compare Vault secret rotation", "Keep the observed event order", "The rotation results are in notes.md"} {
				if !strings.Contains(string(f.got), want) {
					t.Errorf("the text lacks %q: %s", want, f.got)
				}
			}
		})
	}
}

func TestCodexCompactUnsupportedInputItemDoesNotInventSummary(t *testing.T) {
	f := &fake{t: t, refuse: func([]byte) (int, string) { return 400, commandCodeInputRefusal }}
	setup(t, provider.Responses, f)
	code, body := codexPost(t, compactSubagentRequest)
	if code != 400 || body != commandCodeInputRefusal || f.calls != 1 {
		t.Errorf("HTTP %d after %d calls: %s", code, f.calls, body)
	}
}

// The same words from a key or account refusal, or in a reply that
// didn't fail, are no refusal of the input: a 401, 403 or 429 still goes
// back to Codex as it came, never asked as text.
func TestCodexCompactUnsupportedInputWordsOnAnAccountFailureStay(t *testing.T) {
	for _, status := range []int{401, 403, 429} {
		f := &fake{t: t, refuse: func([]byte) (int, string) { return status, commandCodeInputRefusal }}
		setup(t, provider.Responses, f)
		code, body := codexPost(t, compactSubagentRequest)
		if code != status || body != commandCodeInputRefusal || f.calls != 1 {
			t.Errorf("%d: %d %s (last asked %s)", status, code, body, f.got)
		}
	}
}

// hy4InputTypeRefusal is hy4-openai's answer, as #8008 quotes it, to a
// Responses request whose input has an item type its whitelist leaves
// out: no "unsupported_input_item", no param, another code — only
// "input[N].type must be one of" and the allowed types say what refused.
const hy4InputTypeRefusal = `{"id":"err_1","error":{"message":"hy4-openai: input[261].type must be one of: message, function_call, function_call_output, web_search_call, item_reference, reasoning, tool_search_call, tool_search_output (HTTP 400, invalid_input, request id req_1)","type":"invalid_input","param":"","code":""}}`

// compactApplyPatchRequest is a Codex compaction after apply_patch ran
// with the catalog's freeform apply_patch (#8008): the replayed history
// carries custom_tool_call pairs, hy4's whitelist takes none of them,
// and every later turn's compaction failed the same way, the thread
// stuck.
const compactApplyPatchRequest = `{"model":"fake/m1","stream":true,"store":false,"prompt_cache_key":"apply-patch-1","input":[
  {"type":"message","role":"user","content":[{"type":"input_text","text":"Split the retry helper out of send.go."}]},
  {"type":"custom_tool_call","id":"ctc_1","call_id":"call_1","name":"apply_patch","input":"*** Begin Patch\n*** Update File: send.go\n@@\n-func send() {\n+func sendWithRetry() {\n*** End Patch"},
  {"type":"custom_tool_call_output","call_id":"call_1","output":"Success. Updated the following files:\nM send.go"},
  {"type":"message","role":"assistant","content":[{"type":"output_text","text":"The retry helper is in place."}]},
  {"type":"compaction_trigger"}]}`

// hy4Takes is whether hy4's /responses takes a request's input as its
// refusal's whitelist says.
func hy4Takes(t *testing.T, body []byte) bool {
	t.Helper()
	var q struct {
		Input []struct {
			Type string `json:"type"`
		} `json:"input"`
	}
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatalf("summary request: %v: %s", err, body)
	}
	for _, it := range q.Input {
		switch it.Type {
		case "", "message", "function_call", "function_call_output", "web_search_call", "item_reference", "reasoning", "tool_search_call", "tool_search_output":
		default:
			return false
		}
	}
	return true
}

func TestCodexCompactInputTypeWhitelistRefusalIsReturned(t *testing.T) {
	remote := `{"error":{"message":` + quote("Remote MegaPie: fake: "+hy4InputTypeRefusal) + `,"type":"invalid_input"}}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"400", 400, hy4InputTypeRefusal},
		{"another MegaPie's 502", 502, remote},
		{"stream error", 200, sse(`data: {"type":"error",` + strings.TrimPrefix(hy4InputTypeRefusal, "{"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{t: t}
			f.refuse = func(b []byte) (int, string) {
				f.reply = wholeSummary(provider.Responses)
				if !hy4Takes(t, b) {
					if tc.status != 200 {
						return tc.status, tc.body
					}
					f.reply = tc.body
				}
				return 0, ""
			}
			setup(t, provider.Responses, f)
			s := New()
			for i := range 4 {
				rec := codexPostTo(s, compactApplyPatchRequest)
				if tc.status == 200 {
					if rec.Code != 502 || !strings.Contains(rec.Body.String(), "input[261].type") {
						t.Fatalf("error event: %d %s", rec.Code, rec.Body)
					}
				} else if rec.Code != tc.status || rec.Body.String() != tc.body {
					t.Fatalf("upstream error: %d %s", rec.Code, rec.Body)
				}
				if f.calls != i+1 || hy4Takes(t, f.got) {
					t.Fatalf("request %d sent %d times, last %s", i+1, f.calls, f.got)
				}
			}
			for _, want := range []string{"Split the retry helper", "apply_patch", "Begin Patch", "The retry helper is in place"} {
				if !strings.Contains(string(f.got), want) {
					t.Errorf("the text lacks %q: %s", want, f.got)
				}
			}
		})
	}
}

func TestCodexCompactInputTypeWhitelistRefusalDoesNotInventSummary(t *testing.T) {
	f := &fake{t: t, refuse: func([]byte) (int, string) { return 400, hy4InputTypeRefusal }}
	setup(t, provider.Responses, f)
	code, body := codexPost(t, compactApplyPatchRequest)
	if code != 400 || body != hy4InputTypeRefusal || f.calls != 1 {
		t.Errorf("HTTP %d after %d calls: %s", code, f.calls, body)
	}
}
