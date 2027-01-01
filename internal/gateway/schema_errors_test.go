package gateway

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// grokShape422 is xAI's answer to an input item its API doesn't know (#350).
const grokShape422 = `{"error":"Failed to deserialize the JSON body into the target type: input[0]: unknown item type \"additional_tools\"; expected one of: message, reasoning, function_call"}`

// openCodeGoDepth400 is OpenCode Go's answer on muse-spark-1.3-contributor
// to Claude Code's MCP tools (WardLu on #1621, #1870), which magpie showed
// as "400 OpenCode Go: JSON schema exceeds the maximum nesting depth of 10
// levels": the vendor's message in the OpenAI error shape it answers in.
const openCodeGoDepth400 = `{"error":{"message":"JSON schema exceeds the maximum nesting depth of 10 levels","type":"invalid_request_error"}}`

// commandCodeBare400 is Command Code's Provider API turning a request away
// with nothing but its trace id, as lqisgod's usage.jsonl has it (#2313).
const commandCodeBare400 = `{"message":"invalid request error trace_id: 251c3c29761c17fdc459480ed9c68932","type":"invalid_request_error"}`

// tokenFreeAnyOf400 is a relay's (sub2api, TokenFree) answer passing Google's
// own Gemini on, which turned a tool's parameters away over a description
// beside an anyOf, as worksyang's gateway log has it (#5374): Google's Schema
// takes an anyOf alone. A relay saying Google's words on writes them
// camel-case, the field in backticks, no path — not the
// function_declarations[N].parameters shape shapeWords' Google branch reads.
const tokenFreeAnyOf400 = `{"error":{"message":"TokenFree: Unable to submit request because ` + "`paseo_respond_to_permission`" + ` functionDeclaration ` + "`parameters.response`" + ` schema specified other fields alongside any_of. When using any_of, it must be the only field set. Learn more: https://ai.google.dev/gemini-api/docs","type":"api_error"}}`

// googleAnyOf400 is Google saying it on a request sent straight: the same
// fixed wording, no relay in front of it.
const googleAnyOf400 = `{"error":{"code":400,"message":"Unable to submit request because ` + "`paseo_respond_to_permission`" + ` functionDeclaration ` + "`parameters.response`" + ` schema specified other fields alongside any_of. When using any_of, it must be the only field set. Learn more: https://ai.google.dev/gemini-api/docs","status":"INVALID_ARGUMENT"}}`

// Google's 400 to it, the reporter's error line in Google's error shape.
const arrayItems400 = `{"error":{"code":400,"message":"* GenerateContentRequest.tools[0].function_declarations[17].parameters.properties[batch].items: missing field.\n* GenerateContentRequest.tools[0].function_declarations[18].parameters.properties[items].items: missing field.\n","status":"INVALID_ARGUMENT"}}`

func TestGroupReturnsSchemaErrors(t *testing.T) {
	for _, x := range []struct {
		status int
		body   string
	}{
		{422, grokShape422},
		{400, `{"error":{"message":"Unknown parameter: 'reasoning.summary'.","code":"unknown_parameter"}}`},
		{400, `{"error":{"message":"messages: field required"}}`},
		{400, `{"error":{"message":"This model's maximum context length is 128000 tokens"}}`},
		{500, grokShape422},
		{400, openCodeGoDepth400},
		{400, `OpenCode Go: JSON schema exceeds the maximum nesting depth of 10 levels`},
		{400, `{"error":{"message":"tools.0.input_schema: Field required"}}`},
		{400, `{"error":{"message":"Invalid schema for function 'x': 'object' is not a valid type"}}`},
		{400, commandCodeBare400},
		{400, `Command Code: ` + commandCodeBare400},
		{400, `{"message":"{\"message\":\"invalid request error trace_id: a050673b3298a747a15895803095bcf0\",\"type\":\"invalid_request_error\"}\n","type":"invalid_request_error"}`},
		{422, `{"message":"{\"message\":\"invalid request error trace_id: f9965636e3da815215348ef4ddf2ae63\",\"type\":\"invalid_request_error\"}\n","type":"server_error"}`},
		{400, `{"message":"The input is longer than the model's context length trace_id: e811a6f10da868000cc12a043c07a73b","type":"invalid_request_error"}`},
		{400, `{"error":{"message":"Invalid option: expected one of \"low\"|\"medium\"|\"high\"|\"xhigh\"|\"max\"","type":"invalid_request_error","param":"reasoning_effort"}}`},
		{400, `{"message":"invalid request error trace_id: 251c3c29761c17fdc459480ed9c68932: messages.3.content too long","type":"invalid_request_error"}`},
		{400, tokenFreeAnyOf400},
		{422, tokenFreeAnyOf400},
		{400, googleAnyOf400},
		{400, `{"error":{"message":"* GenerateContentRequest.tools[0].function_declarations[2].name: Invalid function name.","status":"INVALID_ARGUMENT"}}`},
		{400, arrayItems400},
		{400, `{"error":{"message":"Antigravity: * GenerateContentRequest.tools[0].function_declarations[26].parameters.properties[batch].items: missing field.\n"}}`},
		{400, `{"error":{"code":400,"message":"Invalid JSON payload received. Unknown name \"exclusiveMinimum\" at 'request.tools[0].function_declarations[3].parameters.properties[0].value': Cannot find field.","status":"INVALID_ARGUMENT"}}`},
		{400, `{"error":{"code":400,"message":"* GenerateContentRequest.tools[0].function_declarations[2].name: Invalid function name.","status":"INVALID_ARGUMENT"}}`},
		{400, `{"error":{"code":400,"message":"* GenerateContentRequest.contents: contents is not specified\n","status":"INVALID_ARGUMENT"}}`},
		{500, arrayItems400},
	} {
		t.Run(http.StatusText(x.status), func(t *testing.T) { assertGroupError(t, x.status, x.body, x.body == commandCodeBare400) })
	}
}

func assertGroupError(t *testing.T, status int, refusal string, stream bool) {
	t.Helper()
	fresh(t)
	a := &scripted{replies: []reply{{status, "", refusal}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	scriptedOn(t, "a", provider.Chat, a)
	scriptedOn(t, "b", provider.Chat, b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	s := New()
	ask := fmt.Sprintf(`{"model":"auto/m","stream":%t,"messages":[{"role":"user","content":"hi"}]}`, stream)
	for turn := 1; turn <= 2; turn++ {
		code, body := postAs(t, s, "", ask)
		if code != status || body != refusal || a.n != turn || b.n != 0 {
			t.Fatalf("turn %d: %d %q (a %d, b %d), want %d %q", turn, code, body, a.n, b.n, status, refusal)
		}
		r := s.trace.routes[len(s.trace.routes)-1]
		if len(r.Tries) != 1 || r.Tries[0].Status != status || r.Tries[0].Rest != nil {
			t.Fatalf("tries %+v", r.Tries)
		}
		checkNoAccountPenalty(t, "a", "a/m", "b", "b/m")
	}
}
