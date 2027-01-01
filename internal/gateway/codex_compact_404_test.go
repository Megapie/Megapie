package gateway

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// compactedText is the summary in a compaction Codex was answered with.
func compactedText(t *testing.T, body string) string {
	t.Helper()
	for _, e := range events(body) {
		if e["type"] != "response.output_item.done" {
			continue
		}
		item := e["item"].(map[string]any)
		enc, _ := item["encrypted_content"].(string)
		if item["type"] != "compaction" || !strings.HasPrefix(enc, magpieCompaction) {
			t.Fatalf("not MegaPie's compaction: %s", body)
		}
		b, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(enc, magpieCompaction))
		return string(b)
	}
	t.Fatalf("no compaction: %s", body)
	return ""
}

const compact404Request = `{"model":"fake/m1","stream":true,"store":false,"include":["reasoning.encrypted_content"],
  "input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"fix the login bug"}]},
  {"type":"reasoning","id":"rs_1","summary":[]},
  {"type":"function_call","id":"fc_1","call_id":"call_1","name":"shell","arguments":"{\"cmd\":\"ls\"}"},
  {"type":"function_call_output","call_id":"call_1","output":"main.go"},
  {"type":"message","role":"assistant","content":[{"type":"output_text","text":"I fixed main.go"}]},
  {"type":"message","role":"user","content":[{"type":"input_text","text":"now add a test"}]},
  {"type":"compaction_trigger"}]}`

const relay404 = `{"error":{"message":"Upstream request failed","type":"upstream_error"}}`

func TestCodexCompact404PreservesHistory(t *testing.T) {
	f := &fake{t: t, reply: sse(
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"SUMMARY"}]}}`,
		`data: {"type":"response.completed","response":{"id":"resp_p","status":"completed","output":[]}}`)}
	// the relay can't serve the items' ids and sealed reasoning
	f.refuse = func(body []byte) (int, string) {
		if strings.Contains(string(body), `"rs_1"`) || strings.Contains(string(body), `"fc_1"`) {
			return 404, relay404
		}
		return 0, ""
	}
	setup(t, provider.Responses, f)
	code, body := codexPost(t, compact404Request)
	if code != 404 || body != relay404 || f.calls != 1 {
		t.Fatalf("%d after %d requests: %s", code, f.calls, body)
	}
	for _, want := range []string{"rs_1", "fc_1", "fix the login bug", "now add a test", "I fixed main.go", "shell", "main.go", "CONTEXT CHECKPOINT COMPACTION"} {
		if !strings.Contains(string(f.got), want) {
			t.Errorf("summary request lacks %q: %s", want, f.got)
		}
	}
}

func TestCodexCompactOtherFailuresStay(t *testing.T) {
	for _, status := range []int{401, 429} {
		f := &fake{t: t, refuse: func([]byte) (int, string) { return status, `{"error":{"message":"nope"}}` }}
		setup(t, provider.Responses, f)
		code, body := codexPost(t, compact404Request)
		if code != status || body != `{"error":{"message":"nope"}}` || f.calls != 1 {
			t.Errorf("%d: %d %s (calls %d)", status, code, body, f.calls)
		}
	}
}

// #1511 (TooPub): a relay answered a magpie model's summary request
// 400 invalid_request_error "apex: Upstream request failed", and Codex's
// compaction stopped there, while Codex asking the same relay itself
// compacted. The reporter's body, as it came.
const relayApex400 = `{"error":{"code":null,"message":"apex: Upstream request failed","param":null,"type":"invalid_request_error"}}`

func TestCodexCompactUpstreamFailed400PreservesInput(t *testing.T) {
	f := &fake{t: t, reply: sse(
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"SUMMARY"}]}}`,
		`data: {"type":"response.completed","response":{"id":"resp_p","status":"completed","output":[]}}`)}
	f.refuse = func(body []byte) (int, string) {
		if strings.Contains(string(body), `"rs_1"`) || strings.Contains(string(body), `"fc_1"`) {
			return 400, relayApex400
		}
		return 0, ""
	}
	setup(t, provider.Responses, f)
	code, body := codexPost(t, compact404Request)
	if code != 400 || body != relayApex400 || f.calls != 1 || !strings.Contains(string(f.got), "fix the login bug") {
		t.Errorf("%d after %d calls: %s, input %s", code, f.calls, body, f.got)
	}
}

func TestCodexCompactUpstreamFailed400AcrossProtocols(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Responses, provider.Chat} {
		f := &fake{t: t, refuse: func([]byte) (int, string) { return 400, relayApex400 }}
		setup(t, proto, f)
		code, body := codexPost(t, compact404Request)
		if code != 400 || !strings.Contains(body, "apex: Upstream request failed") || f.calls != 1 {
			t.Errorf("%s: %d after %d requests: %s", proto, code, f.calls, body)
		}
	}
}

// The relay's words on an account's refusal still go back to Codex.
func TestCodexCompactUpstreamFailedAccountStays(t *testing.T) {
	for _, status := range []int{401, 403, 429} {
		f := &fake{t: t, refuse: func([]byte) (int, string) { return status, relayApex400 }}
		setup(t, provider.Responses, f)
		code, body := codexPost(t, compact404Request)
		if code != status || body != relayApex400 || f.calls != 1 {
			t.Errorf("%d: %d %s (calls %d)", status, code, body, f.calls)
		}
	}
}

func TestCompactionReturnsRefusalWithoutRewritingHistory(t *testing.T) {
	for _, tc := range []struct {
		status     int
		name, body string
	}{
		{404, "endpoint", relay404},
		{400, "role", `{"error":{"type":"invalid_request_error","message":"system messages are not allowed"}}`},
		{400, "relay", relay404},
		{413, "length", `{"error":{"message":"request too large"}}`},
		{429, "quota", backendOut},
		{500, "server", backend500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fake{t: t, code: tc.status, ctype: "application/json", reply: tc.body}
			setup(t, provider.Responses, f)
			s := New()
			for turn := 1; turn <= 4; turn++ {
				r := codexPostTo(s, compact404Request)
				if f.calls != turn || r.Code != tc.status || r.Body.String() != tc.body {
					t.Fatalf("client request %d sent %d times: %d %.270s", turn, f.calls, r.Code, r.Body)
				}
			}
		})
	}
}

func TestCompactionDoesNotInventSummary(t *testing.T) {
	for name, reply := range map[string]string{
		"cut":        sse(`data: {"type":"response.created","response":{"id":"r0","status":"in_progress"}}`),
		"tool":       sse(`data: {"type":"response.completed","response":{"id":"r1","status":"completed","output":[{"type":"function_call","name":"shell","call_id":"c1","arguments":"{}"}]}}`),
		"empty":      sse(`data: {"type":"response.completed","response":{"id":"r1","status":"completed","output":[]}}`),
		"incomplete": sse(`data: {"type":"response.completed","response":{"id":"r1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[]}}`),
	} {
		t.Run(name, func(t *testing.T) {
			f := &fake{t: t, reply: reply}
			setup(t, provider.Responses, f)
			r := codexPostTo(New(), compact404Request)
			if f.calls != 1 || r.Code != 502 || !strings.Contains(r.Body.String(), "error") || strings.Contains(r.Body.String(), "encrypted_content") {
				t.Fatalf("summary sent %d times: %d %.270s", f.calls, r.Code, r.Body)
			}
		})
	}
}
